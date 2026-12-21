//go:build darwin || linux

package hosted

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const waitLimit = 10 * time.Second

// shortDir returns a private directory short enough for a socket path.
func shortDir(t *testing.T) string {
	t.Helper()
	// t.TempDir paths on macOS can exceed the 103-byte sun_path limit.
	dir, err := os.MkdirTemp("/tmp", "hosted-") //nolint:usetesting // t.TempDir is too long for sun_path on macOS, see above
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// harness is a served Host and an HTTP client that dials its socket.
type harness struct {
	t      *testing.T
	path   string
	client *http.Client

	stopOnce sync.Once
	stop     context.CancelFunc
	served   chan error
	result   error
}

func newHarness(t *testing.T, opts Options) *harness {
	t.Helper()
	host := listenHost(t, opts)
	return serveHarness(t, host, unixClient(host.opts.SocketPath))
}

func listenHost(t *testing.T, opts Options) *Host {
	t.Helper()
	if opts.SocketPath == "" {
		opts.SocketPath = filepath.Join(shortDir(t), "h.sock")
	}
	host, err := Listen(opts)
	if err != nil {
		t.Fatal(err)
	}
	return host
}

func serveHarness(t *testing.T, host *Host, client *http.Client) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{t: t, path: host.opts.SocketPath, client: client, stop: cancel, served: make(chan error, 1)}
	go func() { h.served <- host.Serve(ctx) }()
	t.Cleanup(func() {
		if err := h.shutdown(); err != nil {
			t.Errorf("Serve: %v", err)
		}
		h.client.CloseIdleConnections()
	})
	return h
}

// newPipeHarness uses net.Pipe instead of socket I/O so that HTTP writes
// and their deadlines both participate in a synctest bubble.
func newPipeHarness(t *testing.T, opts Options) (*harness, *pipeListener) {
	t.Helper()
	host := listenHost(t, opts)
	ln := &pipeListener{Listener: host.ln, incoming: make(chan net.Conn), closed: make(chan struct{})}
	host.ln = ln
	return serveHarness(t, host, &http.Client{Transport: &http.Transport{DialContext: ln.dial}}), ln
}

type pipeListener struct {
	net.Listener // owns the reserved socket, but never accepts from it
	incoming     chan net.Conn
	closed       chan struct{}
	closeOnce    sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.incoming:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() (err error) {
	l.closeOnce.Do(func() {
		close(l.closed)
		err = l.Listener.Close()
	})
	return err
}

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	server, client := net.Pipe()
	var err error
	select {
	case l.incoming <- server:
		return client, nil
	case <-l.closed:
		err = net.ErrClosed
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = server.Close()
	_ = client.Close()
	return nil, err
}

func unixClient(path string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}
}

// shutdown stops Serve and returns its result.
func (h *harness) shutdown() error {
	h.stopOnce.Do(func() {
		h.stop()
		select {
		case h.result = <-h.served:
		case <-time.After(waitLimit):
			h.result = errors.New("Serve did not return")
		}
	})
	return h.result
}

// reply is a whole non-streaming response.
type reply struct {
	status int
	header http.Header
	body   []byte
}

func (h *harness) request(method, path string, body []byte) *http.Request {
	h.t.Helper()
	req, err := http.NewRequestWithContext(h.t.Context(), method, "http://host"+path, bytes.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	return req
}

func (h *harness) do(method, path string, body []byte) reply {
	h.t.Helper()
	resp, err := h.client.Do(h.request(method, path, body))
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: b}
}

func decode[T any](t *testing.T, r reply) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.body, &v); err != nil {
		t.Fatalf("decode %d response %q: %v", r.status, r.body, err)
	}
	return v
}

// wantError checks an error response's status, content type and code.
func wantError(t *testing.T, resp reply, status int, code wire.ErrorCode) wire.Error {
	t.Helper()
	if resp.status != status {
		t.Errorf("status = %d, want %d", resp.status, status)
	}
	if ct := resp.header.Get("Content-Type"); ct != wire.ContentJSON {
		t.Errorf("Content-Type = %q, want %q", ct, wire.ContentJSON)
	}
	e := decode[wire.ErrorResponse](t, resp).Error
	if e.Code != code || e.Message == "" {
		t.Errorf("error = %+v, want code %q with a message", e, code)
	}
	return e
}

func startBody(id, prompt string) []byte {
	b, _ := json.Marshal(wire.StartRequest{RequestID: id, Prompt: prompt}) //nolint:errchkjson // a plain struct always marshals
	return b
}

func (h *harness) startResp(id, prompt string) reply {
	return h.do(http.MethodPost, "/v1/runs", startBody(id, prompt))
}

// start starts a run and expects status.
func (h *harness) start(id, prompt string, status int) wire.StartResponse {
	h.t.Helper()
	resp := h.startResp(id, prompt)
	if resp.status != status {
		h.t.Fatalf("start status = %d (%s), want %d", resp.status, resp.body, status)
	}
	return decode[wire.StartResponse](h.t, resp)
}

func (h *harness) snapshot(id string) wire.Snapshot {
	h.t.Helper()
	resp := h.do(http.MethodGet, "/v1/runs/"+id, nil)
	if resp.status != http.StatusOK {
		h.t.Fatalf("snapshot status = %d", resp.status)
	}
	return decode[wire.Snapshot](h.t, resp)
}

func (h *harness) cancel(id string) wire.Snapshot {
	h.t.Helper()
	resp := h.do(http.MethodPost, "/v1/runs/"+id+"/cancel", nil)
	if resp.status != http.StatusOK {
		h.t.Fatalf("cancel status = %d", resp.status)
	}
	return decode[wire.Snapshot](h.t, resp)
}

// stream is an open events stream.
type stream struct {
	t    *testing.T
	resp *http.Response
	dec  *json.Decoder
}

func (h *harness) stream(id, query string) *stream {
	h.t.Helper()
	resp, err := h.client.Do(h.request(http.MethodGet, "/v1/runs/"+id+"/events"+query, nil))
	if err != nil {
		h.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		h.t.Fatalf("events status = %d (%s)", resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); ct != wire.ContentStream {
		h.t.Errorf("Content-Type = %q, want %q", ct, wire.ContentStream)
	}
	s := &stream{t: h.t, resp: resp, dec: json.NewDecoder(resp.Body)}
	h.t.Cleanup(s.close)
	return s
}

// next returns the next frame, or false at the end of the stream.
func (s *stream) next() (wire.Frame, bool) {
	s.t.Helper()
	var f wire.Frame
	err := s.dec.Decode(&f)
	if errors.Is(err, io.EOF) {
		return f, false
	}
	if err != nil {
		s.t.Fatalf("read frame: %v", err)
	}
	if (f.Event == nil) == (f.Snapshot == nil) {
		s.t.Fatalf("frame %+v must set exactly one of event and snapshot", f)
	}
	return f, true
}

func (s *stream) mustNext() wire.Frame {
	s.t.Helper()
	f, ok := s.next()
	if !ok {
		s.t.Fatal("stream ended early")
	}
	return f
}

// rest reads frames until the stream ends and checks that it ends after
// the frame that reports the end of the run.
func (s *stream) rest() []wire.Frame {
	s.t.Helper()
	var frames []wire.Frame
	for {
		f, ok := s.next()
		if !ok {
			break
		}
		frames = append(frames, f)
	}
	if len(frames) > 0 && !endsRun(frames[len(frames)-1]) {
		s.t.Fatalf("stream closed after %+v, which does not end the run", frames[len(frames)-1])
	}
	return frames
}

func (s *stream) close() { _ = s.resp.Body.Close() }

// collect reads a whole events stream.
func (h *harness) collect(id, query string) []wire.Frame {
	h.t.Helper()
	frames := h.stream(id, query).rest()
	if len(frames) == 0 {
		h.t.Fatal("empty stream")
	}
	return frames
}

func endsRun(f wire.Frame) bool {
	return (f.Event != nil && f.Event.Kind == wire.EventOutcome) ||
		(f.Snapshot != nil && f.Snapshot.Status == wire.StatusEnded)
}

// apply applies frames in order to text, as a client does, and returns the
// text and the result, if any. It fails on a gap in event cursors.
func apply(t *testing.T, text string, cursor uint64, frames []wire.Frame) (string, *wire.Result) {
	t.Helper()
	var res *wire.Result
	for _, f := range frames {
		if f.Snapshot != nil {
			text, cursor, res = f.Snapshot.Text, f.Snapshot.Cursor, f.Snapshot.Result
			continue
		}
		if f.Cursor != cursor+1 {
			t.Fatalf("event cursor %d follows %d", f.Cursor, cursor)
		}
		cursor = f.Cursor
		switch f.Event.Kind {
		case wire.EventText:
			text += f.Event.Text
		case wire.EventOutcome:
			res = f.Event.Result
		default:
		}
	}
	return text, res
}

func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitLimit):
		t.Fatal("timed out waiting")
		var zero T
		return zero
	}
}

// fake is a scripted RunFunc driven by the test through channels.
type fake struct {
	calls   atomic.Int32
	entered chan struct{} // one value per call
	begin   chan struct{} // nil, or closed to let runs emit started
	steps   chan inference.Event
	acked   chan struct{}
	end     chan inference.Result
	stopped chan struct{} // one value per run that saw its context end
	hold    chan struct{} // nil, or closed to let a stopped run return
}

func newFake() *fake {
	return &fake{
		entered: make(chan struct{}, 64),
		steps:   make(chan inference.Event),
		acked:   make(chan struct{}),
		end:     make(chan inference.Result),
		stopped: make(chan struct{}, 64),
	}
}

func (f *fake) run(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error) {
	n := f.calls.Add(1)
	f.entered <- struct{}{}
	if strings.HasPrefix(prompt, "reject") {
		return inference.Result{}, &inference.InputError{Field: "prompt", Message: "the prompt was rejected"}
	}
	if f.begin != nil {
		select {
		case <-f.begin:
		case <-ctx.Done():
			return inference.Result{}, ctx.Err()
		}
	}
	info := inference.RunInfo{RunID: fmt.Sprintf("run-%d", n), Upstream: "up", Model: "model"}
	obs(inference.Event{Kind: inference.EventStarted, Run: info})
	for {
		select {
		case ev := <-f.steps:
			obs(ev)
			f.acked <- struct{}{}
		case res := <-f.end:
			res.RunInfo = info
			return res, nil
		case <-ctx.Done():
			obs(inference.Event{Kind: inference.EventState, State: inference.StateStopping})
			f.stopped <- struct{}{}
			if f.hold != nil {
				<-f.hold
			}
			return inference.Result{RunInfo: info, Outcome: inference.OutcomeCancelled, Upstream: inference.UpstreamUnknown}, nil
		}
	}
}

// emit has the active run report evs and waits until it did.
func (f *fake) emit(evs ...inference.Event) {
	for _, ev := range evs {
		f.steps <- ev
		<-f.acked
	}
}

func (f *fake) text(parts ...string) {
	for _, p := range parts {
		f.emit(inference.Event{Kind: inference.EventText, Text: p})
	}
}

func (f *fake) complete() {
	f.end <- inference.Result{Outcome: inference.OutcomeCompleted, Upstream: inference.UpstreamReported}
}

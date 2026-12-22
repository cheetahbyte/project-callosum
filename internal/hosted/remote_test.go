//go:build darwin || linux

// Acceptance tests for paired remote clients: a real host serving its
// socket and a loopback TLS listener with a pinned self-signed
// certificate, a real client registry in a temporary directory, and real
// clients on both. Runs are a gated RunFunc driven through channels.
package hosted_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// gated is a RunFunc that starts a run only when the test releases it and
// then reports what the test sends it. Drive one run at a time.
type gated struct {
	calls   atomic.Int32
	entered chan struct{} // one value per call
	begin   chan struct{} // one value lets one run start
	steps   chan inference.Event
	acked   chan struct{}
	end     chan struct{}
}

func newGated() *gated {
	return &gated{
		entered: make(chan struct{}, 64),
		begin:   make(chan struct{}),
		steps:   make(chan inference.Event),
		acked:   make(chan struct{}),
		end:     make(chan struct{}),
	}
}

func (g *gated) run(ctx context.Context, _ string, obs inference.Observer) (inference.Result, error) {
	n := g.calls.Add(1)
	g.entered <- struct{}{}
	select {
	case <-g.begin:
	case <-ctx.Done():
		return inference.Result{}, ctx.Err()
	}
	info := inference.RunInfo{RunID: fmt.Sprintf("run-%d", n), Upstream: "up", Model: "model"}
	obs(inference.Event{Kind: inference.EventStarted, Run: info})
	for {
		select {
		case ev := <-g.steps:
			obs(ev)
			g.acked <- struct{}{}
		case <-g.end:
			return inference.Result{RunInfo: info, Outcome: inference.OutcomeCompleted, Upstream: inference.UpstreamReported}, nil
		case <-ctx.Done():
			return inference.Result{RunInfo: info, Outcome: inference.OutcomeCancelled, Upstream: inference.UpstreamUnknown}, nil
		}
	}
}

// text has the active run report each part once it did.
func (g *gated) text(ctx context.Context, t *testing.T, parts ...string) {
	t.Helper()
	for _, p := range parts {
		select {
		case g.steps <- inference.Event{Kind: inference.EventText, Text: p}:
		case <-ctx.Done():
			t.Fatal("timed out sending a step")
		}
		receive(ctx, t, g.acked)
	}
}

func (g *gated) wantCalls(t *testing.T, want int32) {
	t.Helper()
	if got := g.calls.Load(); got != want {
		t.Errorf("the RunFunc was called %d times, want %d", got, want)
	}
}

func TestServeRemoteDoesNotAcceptUncheckedTCPListener(t *testing.T) {
	listenerParam := reflect.TypeOf((*hosted.Host).ServeRemote).In(2)
	if reflect.TypeFor[*net.TCPListener]().AssignableTo(listenerParam) {
		t.Fatal("ServeRemote accepts a raw TCP listener that has not passed the remote transport policy")
	}
}

func TestServeRemoteRequiresListenerFromRemoteListen(t *testing.T) {
	h, err := hosted.Listen(hosted.Options{SocketPath: filepath.Join(shortDir(t), "h.sock"), Run: newGated().run})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := h.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	registry, err := remote.Open(filepath.Join(t.TempDir(), "clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	opts := hosted.RemoteOptions{Registry: registry}
	for name, ln := range map[string]*remote.Listener{"nil": nil, "zero": {}} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), testLimit)
			defer cancel()
			if serveErr := h.ServeRemote(ctx, ln, opts); serveErr == nil || !strings.Contains(serveErr.Error(), "remote.Listen") {
				t.Fatalf("ServeRemote error = %v, want a refusal pointing to remote.Listen", serveErr)
			}
		})
	}

	// Rejected inputs must leave the host free to serve a valid listener.
	ln, err := remote.Listen(t.Context(), "127.0.0.1:0", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), testLimit)
	served := make(chan error, 1)
	go func() { served <- h.ServeRemote(ctx, ln, opts) }()
	t.Cleanup(func() {
		cancel()
		defer func() { _ = ln.Close() }()
		wait, stop := context.WithTimeout(context.Background(), testLimit)
		defer stop()
		if serveErr := receive(wait, t, served); serveErr != nil {
			t.Error(serveErr)
		}
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/v1/runs", nil)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("uncredentialed loopback request = %s, want 401", res.Status)
	}
}

// remoteHost is a host served on its socket and on a loopback TLS port.
type remoteHost struct {
	t            *testing.T
	sock, base   string
	registry     *remote.Registry
	registryPath string
	cert         tls.Certificate
	fingerprint  string
}

func serveRemote(t *testing.T, opts hosted.Options, ropts hosted.RemoteOptions) *remoteHost {
	t.Helper()
	dir := t.TempDir()
	rh := &remoteHost{t: t, sock: filepath.Join(shortDir(t), "h.sock"), registryPath: filepath.Join(dir, "clients.json")}
	var err error
	if rh.registry, err = remote.Open(rh.registryPath); err != nil {
		t.Fatal(err)
	}
	if rh.cert, err = remote.LoadOrCreateCertificate(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")); err != nil {
		t.Fatal(err)
	}
	if rh.fingerprint, err = remote.Fingerprint(rh.cert); err != nil {
		t.Fatal(err)
	}
	ln, err := remote.Listen(t.Context(), "127.0.0.1:0", remote.ServerTLS(rh.cert))
	if err != nil {
		t.Fatal(err)
	}
	rh.base = "https://" + ln.Addr().String()

	opts.SocketPath = rh.sock
	h, err := hosted.Listen(opts)
	if err != nil {
		t.Fatal(err)
	}
	ropts.Registry = rh.registry
	ctx, cancel := context.WithCancel(context.Background())
	served, remoteServed := make(chan error, 1), make(chan error, 1)
	go func() { served <- h.Serve(ctx) }()
	go func() { remoteServed <- h.ServeRemote(ctx, ln, ropts) }()
	t.Cleanup(func() {
		cancel()
		for name, ch := range map[string]chan error{"Serve": served, "ServeRemote": remoteServed} {
			select {
			case err := <-ch:
				if err != nil {
					t.Errorf("%s: %v", name, err)
				}
			case <-time.After(testLimit):
				t.Errorf("%s did not return", name)
			}
		}
	})
	return rh
}

// enroll pairs a client and returns its enrollment as the user carries it.
func (rh *remoteHost) enroll(name string) remote.Enrollment {
	rh.t.Helper()
	e, err := rh.registry.Pair(name)
	if err != nil {
		rh.t.Fatal(err)
	}
	e.Fingerprint = rh.fingerprint
	return e
}

func (rh *remoteHost) pair(name string) (*client.Client, remote.Enrollment) {
	rh.t.Helper()
	e := rh.enroll(name)
	return remoteClient(rh.t, rh.base, e), e
}

func remoteClient(t *testing.T, base string, e remote.Enrollment) *client.Client {
	t.Helper()
	c, err := client.NewRemote(base, e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func subscribe(ctx context.Context, t *testing.T, c *client.Client) *client.Subscription {
	t.Helper()
	s, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func send(ctx context.Context, t *testing.T, s *client.Subscription, msg wire.ClientMessage) {
	t.Helper()
	if err := s.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
}

func next(ctx context.Context, t *testing.T, s *client.Subscription) wire.ServerMessage {
	t.Helper()
	msg, err := s.Next(ctx)
	if err != nil {
		t.Fatalf("subscription: %v", err)
	}
	return msg
}

// untilOutcome reads a run's messages to its outcome and returns its
// frames.
func untilOutcome(ctx context.Context, t *testing.T, s *client.Subscription, runID string) []wire.Frame {
	t.Helper()
	var frames []wire.Frame
	for {
		msg := next(ctx, t, s)
		if msg.RunID != runID || msg.Frame == nil {
			t.Fatalf("unexpected message %s while following %s", dump(msg), runID)
		}
		frames = append(frames, *msg.Frame)
		if runEnded(*msg.Frame) {
			return frames
		}
	}
}

// startGated starts a run with c and lets it begin.
func startGated(ctx context.Context, t *testing.T, c *client.Client, g *gated, requestID, prompt string) wire.StartResponse {
	t.Helper()
	type result struct {
		resp wire.StartResponse
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := c.Start(ctx, wire.StartRequest{RequestID: requestID, Prompt: prompt})
		done <- result{resp, err}
	}()
	receive(ctx, t, g.entered)
	release(ctx, t, g.begin)
	r := receive(ctx, t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.resp
}

func runEnded(f wire.Frame) bool {
	return (f.Event != nil && f.Event.Kind == wire.EventOutcome) || (f.Snapshot != nil && f.Snapshot.Status == wire.StatusEnded)
}

func ptr[T any](v T) *T { return &v }

func TestRemoteAndSocketClientsShareOneRun(t *testing.T) {
	ctx := testCtx(t)
	g := newGated()
	rh := serveRemote(t, hosted.Options{Run: g.run}, hosted.RemoteOptions{})
	laptop, _ := rh.pair("laptop")
	local := client.New(rh.sock)

	sub := subscribe(ctx, t, laptop)
	send(ctx, t, sub, wire.ClientMessage{Type: wire.MessageSubscribe, Runs: true})
	if msg := next(ctx, t, sub); msg.Type != wire.MessageRuns || len(msg.Runs) != 0 {
		t.Fatalf("first run list = %s, want an empty one", dump(msg))
	}

	// A remote path names a file of the wrong machine.
	_, err := laptop.Start(ctx, wire.StartRequest{RequestID: "req-file", Prompt: "p", Attachments: []string{"/etc/hosts"}})
	wantCode(t, "remote attachment", err, wire.CodeInvalidRequest)

	run := startGated(ctx, t, laptop, g, "req-1", "the prompt").Run
	if msg := next(ctx, t, sub); msg.Type != wire.MessageRuns || len(msg.Runs) != 1 || msg.Runs[0].RunID != run.RunID {
		t.Fatalf("run list after the start = %s, want the run", dump(msg))
	}

	send(ctx, t, sub, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: run.RunID})
	first := next(ctx, t, sub)
	if first.Type != wire.MessageFrame || first.Frame == nil || first.Frame.Snapshot == nil {
		t.Fatalf("first frame = %s, want a snapshot", dump(first))
	}
	lo := observe(ctx, t, local, run.RunID, client.Latest(), nil).connected(ctx)

	g.text(ctx, t, "Hello, ", "world.")
	release(ctx, t, g.end)

	var remoteFrames []wire.Frame
	var lists [][]wire.Snapshot
	for len(remoteFrames) == 0 || !runEnded(remoteFrames[len(remoteFrames)-1]) || len(lists) == 0 || len(lists[len(lists)-1]) != 0 {
		switch msg := next(ctx, t, sub); {
		case msg.Type == wire.MessageRuns:
			lists = append(lists, msg.Runs)
		case msg.Type == wire.MessageFrame && msg.RunID == run.RunID:
			remoteFrames = append(remoteFrames, *msg.Frame)
		default:
			t.Fatalf("unexpected message %s", dump(msg))
		}
	}
	localFrames, err := lo.end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := dump(eventsAfter(remoteFrames, first.Frame.Cursor)), dump(eventsAfter(localFrames, first.Frame.Cursor)); got != want {
		t.Errorf("remote events %s differ from socket events %s", got, want)
	}
	wantEnded(t, fold(t, client.View{}, append([]wire.Frame{*first.Frame}, remoteFrames...)), run.RunID, "Hello, world.", "completed")
	wantEnded(t, fold(t, client.View{}, localFrames), run.RunID, "Hello, world.", "completed")
	g.wantCalls(t, 1)
}

func TestRemoteClientSendsNoSecretToAnotherCertificateAndNeedsACredential(t *testing.T) {
	ctx := testCtx(t)
	g := newGated()
	rh := serveRemote(t, hosted.Options{Run: g.run}, hosted.RemoteOptions{})
	enrollment := rh.enroll("laptop")

	// An impostor at another address with another certificate.
	other, err := remote.LoadOrCreateCertificate(filepath.Join(t.TempDir(), "c.pem"), filepath.Join(t.TempDir(), "k.pem"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := remote.Listen(ctx, "127.0.0.1:0", remote.ServerTLS(other))
	if err != nil {
		t.Fatal(err)
	}
	var reached atomic.Int32
	impostor := &http.Server{
		Handler:           http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }),
		ReadHeaderTimeout: time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go func() { _ = impostor.Serve(ln) }()
	t.Cleanup(func() { _ = impostor.Close() })

	fooled := remoteClient(t, "https://"+ln.Addr().String(), enrollment)
	if _, err := fooled.Start(ctx, wire.StartRequest{RequestID: "r", Prompt: "p"}); !errors.Is(err, remote.ErrPinMismatch) {
		t.Errorf("start at the impostor = %v, want ErrPinMismatch", err)
	}
	if _, err := fooled.Subscribe(ctx); !errors.Is(err, remote.ErrPinMismatch) {
		t.Errorf("subscribe at the impostor = %v, want ErrPinMismatch", err)
	}
	if reached.Load() != 0 {
		t.Fatalf("the impostor received %d requests", reached.Load())
	}
	if _, err := client.NewRemote("http://"+strings.TrimPrefix(rh.base, "https://"), enrollment); err == nil {
		t.Error("a client for a plaintext URL was created")
	}

	// Requests to the real host without a valid credential start nothing.
	bare := &http.Client{Transport: &http.Transport{TLSClientConfig: trustOnly(t, rh.cert)}}
	t.Cleanup(bare.CloseIdleConnections)
	_, secret, _ := strings.Cut(strings.TrimPrefix(enrollment.Token, "cal1."), ".")
	// Always change the secret: a real one can already start with x.
	first := "x"
	if strings.HasPrefix(secret, first) {
		first = "y"
	}
	for name, tc := range map[string]struct {
		path, authorization string
		code                wire.ErrorCode
	}{
		"no credential":       {path: "/v1/runs", code: wire.CodeUnauthenticated},
		"wrong secret":        {path: "/v1/runs", authorization: "Bearer " + strings.TrimSuffix(enrollment.Token, secret) + first + secret[1:], code: wire.CodeUnauthenticated},
		"secret in the query": {path: "/v1/runs?token=" + enrollment.Token, code: wire.CodeUnauthenticated},
		"subscribe without":   {path: "/v1/subscribe", code: wire.CodeUnauthenticated},
	} {
		method, body := http.MethodPost, `{"request_id":"r","prompt":"p"}`
		if strings.HasPrefix(tc.path, "/v1/subscribe") {
			method, body = http.MethodGet, ""
		}
		req, err := http.NewRequestWithContext(ctx, method, rh.base+tc.path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if tc.authorization != "" {
			req.Header.Set("Authorization", tc.authorization)
		}
		resp, err := bare.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		e := decodeErr(t, resp)
		_ = resp.Body.Close()
		if e.Code != tc.code {
			t.Errorf("%s: refusal %s, want %s", name, dump(e), tc.code)
		}
	}
	g.wantCalls(t, 0)
}

// trustOnly is a TLS configuration that trusts exactly cert, for requests
// whose headers a test chooses.
func trustOnly(t *testing.T, cert tls.Certificate) *tls.Config {
	t.Helper()
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: leaf.DNSNames[0]}
}

// decodeErr reads a refusal; the caller closes the body.
func decodeErr(t *testing.T, resp *http.Response) wire.Error {
	t.Helper()
	var body wire.ErrorResponse
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("status %d, body %q: %v", resp.StatusCode, raw, err)
	}
	return body.Error
}

func TestRevocationClosesStreamsRefusesCommandsAndKeepsAcceptedWork(t *testing.T) {
	ctx := testCtx(t)
	g := newGated()
	rh := serveRemote(t, hosted.Options{Run: g.run}, hosted.RemoteOptions{})
	phone, phoneEnrollment := rh.pair("phone")
	laptop, _ := rh.pair("laptop")

	run := startGated(ctx, t, phone, g, "req-phone", "work").Run
	phoneSub, laptopSub := subscribe(ctx, t, phone), subscribe(ctx, t, laptop)
	for _, s := range []*client.Subscription{phoneSub, laptopSub} {
		send(ctx, t, s, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: run.RunID})
		if msg := next(ctx, t, s); msg.Frame == nil || msg.Frame.Snapshot == nil {
			t.Fatalf("first message = %s, want a snapshot", dump(msg))
		}
	}
	phoneStream := observe(ctx, t, phone, run.RunID, client.Latest(), nil).connected(ctx)

	// A start of the phone that passed authentication and is held before
	// its acceptance: the host is reading its body.
	held, heldResult := heldStart(ctx, t, rh, phoneEnrollment)

	if err := rh.registry.Revoke("phone"); err != nil {
		t.Fatal(err)
	}

	for {
		if _, err := phoneSub.Next(ctx); err != nil {
			if !client.IsClosed(err, wire.CloseRevoked) {
				t.Fatalf("revoked subscription ended with %v, want close code %d", err, wire.CloseRevoked)
			}
			break
		}
	}
	if frames, err := phoneStream.end(ctx); !errors.Is(err, client.ErrDisconnected) || runEnded(frames[len(frames)-1]) {
		t.Errorf("revoked events stream ended with %v after %s, want a disconnect before the outcome", err, dump(frames))
	}
	if _, err := phone.Start(ctx, wire.StartRequest{RequestID: "req-new", Prompt: "more"}); !client.IsCode(err, wire.CodeRevoked) {
		t.Errorf("start after revocation = %v, want %s", err, wire.CodeRevoked)
	}
	if _, err := phone.Subscribe(ctx); !client.IsCode(err, wire.CodeRevoked) {
		t.Errorf("subscribe after revocation = %v, want %s", err, wire.CodeRevoked)
	}
	_, _ = io.WriteString(held, `{"request_id":"req-held","prompt":"held"}`)
	_ = held.Close()
	if e := receive(ctx, t, heldResult); e.Code != wire.CodeRevoked {
		t.Errorf("held start = %s, want %s", dump(e), wire.CodeRevoked)
	}

	// The run the phone started continues, and the laptop follows it.
	g.text(ctx, t, "still working")
	release(ctx, t, g.end)
	frames := untilOutcome(ctx, t, laptopSub, run.RunID)
	if last := frames[len(frames)-1]; last.Event == nil || last.Event.Result.Outcome != "completed" {
		t.Errorf("laptop's last frame = %s, want completed", dump(last))
	}
	g.wantCalls(t, 1)

	_, secret, _ := strings.Cut(strings.TrimPrefix(phoneEnrollment.Token, "cal1."), ".")
	stored, err := os.ReadFile(rh.registryPath)
	if err != nil {
		t.Fatal(err)
	}
	listed := fmt.Sprintf("%+v", rh.registry.List())
	wantNoSecrets(t, map[string]string{"registry": string(stored), "list": listed, "frames": dump(frames)}, secret)
}

// heldStart sends a start of the enrolled client whose body it holds
// until the test writes and closes the returned writer. It returns once
// the host passed authentication and asked for the body.
func heldStart(ctx context.Context, t *testing.T, rh *remoteHost, e remote.Enrollment) (io.WriteCloser, <-chan wire.Error) {
	t.Helper()
	c, err := e.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	body, w := io.Pipe()
	asked := make(chan struct{})
	trace := &httptrace.ClientTrace{Got100Continue: func() { close(asked) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, rh.base+"/v1/runs", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Expect", "100-continue")
	result := make(chan wire.Error, 1)
	go func() {
		resp, err := c.Do(req)
		if err != nil {
			result <- wire.Error{Message: err.Error()}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		result <- decodeErr(t, resp)
	}()
	receive(ctx, t, asked)
	return w, result
}

func TestRemoteRetriesAcrossTwoClientsDoNoDuplicateWorkAndDiscloseNothing(t *testing.T) {
	ctx := testCtx(t)
	g := newGated()
	rh := serveRemote(t, hosted.Options{Run: g.run}, hosted.RemoteOptions{})
	laptop, _ := rh.pair("laptop")
	phone, _ := rh.pair("phone")
	const prompt = "do the thing"

	// The acknowledgement of a start is lost: the client leaves before the
	// host answers, then resends.
	lost, cancel := context.WithCancel(ctx)
	sent := make(chan error, 1)
	go func() {
		_, err := laptop.Start(lost, wire.StartRequest{RequestID: "req-1", Prompt: prompt})
		sent <- err
	}()
	receive(ctx, t, g.entered)
	cancel()
	if err := receive(ctx, t, sent); err == nil {
		t.Fatal("the cut-off start reported success")
	}
	release(ctx, t, g.begin)
	resent, err := laptop.Start(ctx, wire.StartRequest{RequestID: "req-1", Prompt: prompt})
	if err != nil || !resent.Duplicate || resent.Run.RunID != "run-1" {
		t.Fatalf("resend = %s, %v; want a duplicate of run-1", dump(resent), err)
	}
	g.wantCalls(t, 1)

	// Two concurrent duplicates make one run.
	var wg sync.WaitGroup
	responses := make([]wire.StartResponse, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			responses[i], errs[i] = laptop.Start(ctx, wire.StartRequest{RequestID: "req-2", Prompt: prompt})
		})
	}
	receive(ctx, t, g.entered)
	release(ctx, t, g.begin)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || responses[0].Run.RunID != responses[1].Run.RunID || responses[0].Duplicate == responses[1].Duplicate {
		t.Fatalf("concurrent duplicates = %s, %v; want one run, one duplicate", dump(responses), errs)
	}
	g.wantCalls(t, 2)

	if _, err := laptop.Start(ctx, wire.StartRequest{RequestID: "req-1", Prompt: "something else"}); !client.IsCode(err, wire.CodeRequestConflict) {
		t.Errorf("reuse with another prompt = %v, want %s", err, wire.CodeRequestConflict)
	}
	g.wantCalls(t, 2)

	// Another client's request ID names its own command: the phone neither
	// adopts nor learns about the laptop's run.
	other := startGated(ctx, t, phone, g, "req-1", prompt)
	if other.Duplicate || other.Run.RunID == "run-1" {
		t.Errorf("the phone's req-1 = %s, want its own new run", dump(other))
	}
	if _, err := phone.Start(ctx, wire.StartRequest{RequestID: "req-1", Prompt: prompt}); err != nil {
		t.Errorf("the phone's own resend: %v", err)
	}
	local := startGated(ctx, t, client.New(rh.sock), g, "client:laptop/req-1", prompt)
	if local.Duplicate || local.Run.RunID == "run-1" || local.Run.RunID == other.Run.RunID {
		t.Errorf("the socket client's actor-shaped request ID = %s, want its own new run", dump(local))
	}
	g.wantCalls(t, 4)
}

func TestSubscriptionResumesByCursorOrResets(t *testing.T) {
	ctx := testCtx(t)
	g := newGated()
	rh := serveRemote(t, hosted.Options{Run: g.run, RetainEvents: 4}, hosted.RemoteOptions{})
	laptop, _ := rh.pair("laptop")
	run := startGated(ctx, t, laptop, g, "req-1", "count").Run

	first := subscribe(ctx, t, laptop)
	send(ctx, t, first, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: run.RunID})
	if msg := next(ctx, t, first); msg.Type != wire.MessageFrame || msg.Frame.Snapshot == nil {
		t.Fatalf("first message = %s, want a snapshot frame", dump(msg))
	}
	g.text(ctx, t, "a", "b")
	var last uint64
	for range 2 {
		last = next(ctx, t, first).Frame.Cursor
	}
	_ = first.Close()
	g.text(ctx, t, "c") // missed while disconnected

	// Resuming from the last cursor replays exactly the missed event, then
	// continues live.
	resumed := subscribe(ctx, t, laptop)
	send(ctx, t, resumed, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: run.RunID, After: ptr(last), Instance: resumed.Host.InstanceID})
	if msg := next(ctx, t, resumed); msg.Type != wire.MessageFrame || msg.Frame.Cursor != last+1 || msg.Frame.Event == nil || msg.Frame.Event.Text != "c" {
		t.Fatalf("first resumed message = %s, want the missed event", dump(msg))
	}
	g.text(ctx, t, "d")
	if msg := next(ctx, t, resumed); msg.Frame == nil || msg.Frame.Cursor != last+2 || msg.Frame.Event.Text != "d" {
		t.Fatalf("live message = %s, want the next event", dump(msg))
	}

	// After unsubscribing, the run's events stop.
	send(ctx, t, resumed, wire.ClientMessage{Type: wire.MessageUnsubscribe, RunID: run.RunID})
	if msg := next(ctx, t, resumed); msg.Type != wire.MessageUnsubscribed || msg.RunID != run.RunID {
		t.Fatalf("unsubscribe reply = %s", dump(msg))
	}
	g.text(ctx, t, "e")
	send(ctx, t, resumed, wire.ClientMessage{Type: wire.MessageSubscribe, Runs: true})
	if msg := next(ctx, t, resumed); msg.Type != wire.MessageRuns {
		t.Fatalf("message after unsubscribing = %s, want only the run list", dump(msg))
	}

	// A cursor from another host instance, or outside the retained window,
	// resets with a snapshot of everything so far.
	g.text(ctx, t, "f", "g", "h", "i")
	for name, tc := range map[string]struct {
		instance, reason string
	}{
		"another instance":  {"earlier-host", wire.ResetRestart},
		"outside of window": {resumed.Host.InstanceID, wire.ResetCursor},
	} {
		s := subscribe(ctx, t, laptop)
		send(ctx, t, s, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: run.RunID, After: ptr(last), Instance: tc.instance})
		msg := next(ctx, t, s)
		if msg.Type != wire.MessageReset || msg.Reason != tc.reason || msg.Frame.Snapshot == nil || msg.Frame.Snapshot.Text != "abcdefghi" {
			t.Errorf("%s: first message = %s, want a %s reset with the text so far", name, dump(msg), tc.reason)
		}
	}

	missing := subscribe(ctx, t, laptop)
	send(ctx, t, missing, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: "no-such-run"})
	if msg := next(ctx, t, missing); msg.Type != wire.MessageError || msg.Error.Code != wire.CodeUnknownRun {
		t.Errorf("subscribing to an unknown run = %s, want %s", dump(msg), wire.CodeUnknownRun)
	}
	release(ctx, t, g.end)
	g.wantCalls(t, 1)
}

func TestSlowSubscriberIsDisconnectedWithoutDelayingOthers(t *testing.T) {
	ctx := testCtx(t)
	g := newGated()
	// The write timeout outlasts the test, so that the write blocked on the
	// stalled subscriber completes once it reads again and the close
	// reason follows; a shorter one would only drop it without a reason.
	rh := serveRemote(t, hosted.Options{Run: g.run, RetainEvents: 8, WriteTimeout: time.Minute}, hosted.RemoteOptions{QueueSize: 4})
	laptop, _ := rh.pair("laptop")
	phone, _ := rh.pair("phone")
	run := startGated(ctx, t, laptop, g, "req-1", "talk a lot").Run

	stalled, fast := subscribe(ctx, t, phone), subscribe(ctx, t, laptop)
	for _, s := range []*client.Subscription{stalled, fast} {
		send(ctx, t, s, wire.ClientMessage{Type: wire.MessageSubscribe, RunID: run.RunID})
		if msg := next(ctx, t, s); msg.Frame == nil || msg.Frame.Snapshot == nil {
			t.Fatalf("first message = %s, want a snapshot", dump(msg))
		}
	}
	// Far more output than socket buffers, the queue and the window hold,
	// while the stalled subscriber reads nothing. The fast one keeps pace.
	chunk := strings.Repeat("x", 16<<10)
	const chunks = 2048
	frames := []wire.Frame{}
	for range chunks {
		g.text(ctx, t, chunk)
		msg := next(ctx, t, fast)
		if msg.Type != wire.MessageFrame || msg.Frame.Event == nil {
			t.Fatalf("fast subscriber got %s, want the next event", dump(msg.Type))
		}
		frames = append(frames, *msg.Frame)
	}
	release(ctx, t, g.end)
	frames = append(frames, untilOutcome(ctx, t, fast, run.RunID)...)
	view := fold(t, client.View{RunID: run.RunID, Cursor: 1}, frames)
	if view.Status != wire.StatusEnded || len(view.Text) != chunks*len(chunk) || view.Result.Outcome != "completed" {
		t.Errorf("fast subscriber ended %s with %d text bytes, want completed with %d", view.Status, len(view.Text), chunks*len(chunk))
	}
	for {
		msg, err := stalled.Next(ctx)
		if err != nil {
			if !client.IsClosed(err, wire.CloseOverloaded) {
				t.Errorf("stalled subscriber ended with %v, want close code %d", err, wire.CloseOverloaded)
			}
			break
		}
		if msg.Frame != nil && runEnded(*msg.Frame) {
			t.Fatal("the stalled subscriber received the whole run")
		}
	}
	g.wantCalls(t, 1)
}

func TestDurableRemoteRequestIDsStayScopedAcrossARestart(t *testing.T) {
	ctx := testCtx(t)
	const answer = "Done."
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n != 1 {
			s.answer(answer)
		} else if s.wait(gate) {
			s.toolCall("w1", "write", `{"path":"note","content":"first\n"}`)
		}
	})
	dataDir := filepath.Join(t.TempDir(), "remote")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	registryPath := filepath.Join(dataDir, "clients.json")
	certPath, keyPath := filepath.Join(dataDir, "cert.pem"), filepath.Join(dataDir, "key.pem")

	// serve runs a durable host with a remote listener on the shared
	// registry and certificate, as one restart of the runtime.
	serve := func() (string, func()) {
		registry, err := remote.Open(registryPath)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := remote.LoadOrCreateCertificate(certPath, keyPath)
		if err != nil {
			t.Fatal(err)
		}
		ln, err := remote.Listen(ctx, "127.0.0.1:0", remote.ServerTLS(cert))
		if err != nil {
			t.Fatal(err)
		}
		h, err := hosted.Listen(hosted.Options{SocketPath: e.path, Runtime: e.runtime(runtime.Seams{})})
		if err != nil {
			t.Fatal(err)
		}
		hctx, cancel := context.WithCancel(context.Background())
		served, remoteServed := make(chan error, 1), make(chan error, 1)
		go func() { served <- h.Serve(hctx) }()
		go func() { remoteServed <- h.ServeRemote(hctx, ln, hosted.RemoteOptions{Registry: registry}) }()
		var once sync.Once
		stop := func() {
			once.Do(func() {
				cancel()
				if err := errors.Join(<-served, <-remoteServed); err != nil {
					t.Errorf("serve: %v", err)
				}
			})
		}
		t.Cleanup(stop)
		return "https://" + ln.Addr().String(), stop
	}
	enroll := func(name string) remote.Enrollment {
		registry, err := remote.Open(registryPath)
		if err != nil {
			t.Fatal(err)
		}
		en, err := registry.Pair(name)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := remote.LoadOrCreateCertificate(certPath, keyPath)
		if err != nil {
			t.Fatal(err)
		}
		if en.Fingerprint, err = remote.Fingerprint(cert); err != nil {
			t.Fatal(err)
		}
		return en
	}
	laptopEnrollment, phoneEnrollment := enroll("laptop"), enroll("phone")

	base, stop := serve()
	laptop := remoteClient(t, base, laptopEnrollment)
	socket := client.New(e.path)
	const prompt = "finish it"
	complete := func(c *client.Client, id string) {
		t.Helper()
		view, err := c.Follow(ctx, id, client.Latest(), func(wire.Frame) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		wantEnded(t, view, id, answer, "completed")
	}
	// Local history may already contain an ID shaped like the old remote
	// prefix. The raw local ID and its retry must still work unchanged.
	local := start(ctx, t, socket, "client:laptop/legacy", prompt)
	complete(socket, local.RunID)
	started := start(ctx, t, laptop, "req-1", prompt)
	steer := wire.SteerRequest{RequestID: "steer-1", Message: "change course"}
	localSteer := steer
	localSteer.RequestID = "client:laptop/steer-1"
	steerWith := func(c *client.Client, req wire.SteerRequest, duplicate bool) string {
		t.Helper()
		receipt, err := c.Steer(ctx, started.RunID, req)
		if err != nil || receipt.Duplicate != duplicate || receipt.SteeringID == "" {
			t.Fatalf("steer = %s, %v; want a receipt (duplicate=%v)", dump(receipt), err, duplicate)
		}
		return receipt.SteeringID
	}
	remoteSteering := steerWith(laptop, steer, false)
	localSteering := steerWith(socket, localSteer, false)
	if remoteSteering == localSteering {
		t.Fatal("local and remote steering used the same receipt")
	}
	release(ctx, t, gate)
	complete(laptop, started.RunID)
	stop()

	base, _ = serve()
	laptop = remoteClient(t, base, laptopEnrollment)
	rt := e.runtime(runtime.Seams{})
	remoteRecord, err := rt.RunRecord(ctx, started.RunID)
	if err != nil {
		t.Fatal(err)
	}
	dup, err := laptop.Start(ctx, wire.StartRequest{RequestID: "req-1", Prompt: prompt})
	if err != nil || !dup.Duplicate || dup.Run.RunID != started.RunID {
		t.Fatalf("resend after a restart = %s, %v; want a duplicate of %s", dump(dup), err, started.RunID)
	}
	if steerWith(laptop, steer, true) != remoteSteering || steerWith(socket, localSteer, true) != localSteering {
		t.Fatal("a steering retry did not return its original receipt")
	}
	dup, err = socket.Start(ctx, wire.StartRequest{RequestID: "client:laptop/legacy", Prompt: prompt})
	if err != nil || !dup.Duplicate || dup.Run.RunID != local.RunID {
		t.Fatalf("local resend after a restart = %s, %v; want a duplicate of %s", dump(dup), err, local.RunID)
	}
	separate := start(ctx, t, laptop, "legacy", prompt)
	if separate.RunID == local.RunID {
		t.Fatal("remote start returned the local run")
	}
	complete(laptop, separate.RunID)
	separate = start(ctx, t, socket, remoteRecord.ClientRequest, prompt)
	if separate.RunID == started.RunID {
		t.Fatal("local start returned the remote run")
	}
	complete(socket, separate.RunID)
	phone := remoteClient(t, base, phoneEnrollment)
	own, err := phone.Start(ctx, wire.StartRequest{RequestID: "req-1", Prompt: "finish it"})
	if err != nil || own.Duplicate || own.Run.RunID == started.RunID {
		t.Fatalf("another client's req-1 after a restart = %s, %v; want its own run", dump(own), err)
	}
	complete(phone, own.Run.RunID)
	e.wantModelRequests(6)

	// The work history attributes each run to the client that sent it.
	for runID, actor := range map[string]string{started.RunID: "client:laptop/", own.Run.RunID: "client:phone/"} {
		rec, err := rt.RunRecord(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(rec.ClientRequest, actor) || !strings.HasSuffix(rec.ClientRequest, "/req-1") {
			t.Errorf("run %s has request ID %q, want it attributed to %s", runID, rec.ClientRequest, actor)
		}
	}
}

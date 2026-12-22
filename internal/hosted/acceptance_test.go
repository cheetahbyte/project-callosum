//go:build darwin || linux

// Acceptance tests for local hosted connectivity: a real host serving
// hosted.Inference over its Unix socket, a loopback Soma fixture behind it,
// and real clients in front of it. Steps are gated by channels, never by
// sleeps.
package hosted_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	somawire "github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

const testLimit = 20 * time.Second

// errStop is returned from an Observe callback to disconnect on purpose.
var errStop = errors.New("test disconnected on purpose")

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testLimit)
	t.Cleanup(cancel)
	return ctx
}

// shortDir returns a private directory short enough for a socket path.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hacc-") //nolint:usetesting // t.TempDir paths on macOS exceed the 103-byte sun_path limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// testHost is a served hosted.Host.
type testHost struct {
	host     *hosted.Host
	cancel   context.CancelFunc
	served   chan error
	stopOnce sync.Once
	result   error
}

// serveHost listens on path and serves it until stop or the end of the test.
func serveHost(t *testing.T, path string, opts hosted.Options) *testHost {
	t.Helper()
	opts.SocketPath = path
	h, err := hosted.Listen(opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	th := &testHost{host: h, cancel: cancel, served: make(chan error, 1)}
	go func() { th.served <- h.Serve(ctx) }()
	t.Cleanup(func() {
		if err := th.stop(); err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return th
}

// stop ends Serve and returns its result.
func (h *testHost) stop() error {
	h.stopOnce.Do(func() {
		h.cancel()
		select {
		case h.result = <-h.served:
		case <-time.After(testLimit):
			h.result = errors.New("Serve did not return")
		}
	})
	return h.result
}

// observer collects the frames of one Observe or Follow call.
type observer struct {
	t      *testing.T
	frames chan wire.Frame
	done   chan error
	view   client.View // Follow's result; valid once done delivered
	seen   []wire.Frame
}

func newObserver(t *testing.T) *observer {
	t.Helper()
	return &observer{t: t, frames: make(chan wire.Frame, 1024), done: make(chan error, 1)}
}

// record is the frame callback. stop, when not nil, disconnects after the
// first frame it accepts.
func (o *observer) record(stop func(wire.Frame) bool) func(wire.Frame) error {
	return func(f wire.Frame) error {
		o.frames <- f
		if stop != nil && stop(f) {
			return errStop
		}
		return nil
	}
}

func observe(ctx context.Context, t *testing.T, c *client.Client, runID string, from client.Position, stop func(wire.Frame) bool) *observer {
	t.Helper()
	o := newObserver(t)
	go func() { o.done <- c.Observe(ctx, runID, from, o.record(stop)) }()
	return o
}

func follow(ctx context.Context, t *testing.T, c *client.Client, runID string, from client.Position) *observer {
	t.Helper()
	o := newObserver(t)
	go func() {
		v, err := c.Follow(ctx, runID, from, o.record(nil))
		o.view = v
		o.done <- err
	}()
	return o
}

// next returns the next frame, failing when the stream ends first.
func (o *observer) next(ctx context.Context) wire.Frame {
	o.t.Helper()
	take := func(f wire.Frame) wire.Frame {
		o.seen = append(o.seen, f)
		return f
	}
	select {
	case f := <-o.frames:
		return take(f)
	case err := <-o.done:
		o.done <- err
		// Every frame is queued before the call returns.
		select {
		case f := <-o.frames:
			return take(f)
		default:
		}
		o.t.Fatalf("stream ended (%v) before the expected frame; frames: %s", err, dump(o.seen))
	case <-ctx.Done():
		o.t.Fatalf("timed out waiting for a frame; frames so far: %s", dump(o.seen))
	}
	return wire.Frame{}
}

// connected waits for the opening snapshot of a stream begun with Latest,
// so that every later fragment arrives as an event.
func (o *observer) connected(ctx context.Context) *observer {
	o.t.Helper()
	if f := o.next(ctx); f.Snapshot == nil {
		o.t.Fatalf("first frame = %s, want a snapshot", dump(f))
	}
	return o
}

// untilText reads frames up to the text event carrying text.
func (o *observer) untilText(ctx context.Context, text string) {
	o.t.Helper()
	for {
		if f := o.next(ctx); f.Event != nil && f.Event.Kind == wire.EventText && f.Event.Text == text {
			return
		}
	}
}

// end waits for the call to return and gives every frame it received.
func (o *observer) end(ctx context.Context) ([]wire.Frame, error) {
	o.t.Helper()
	var err error
	select {
	case err = <-o.done:
	case <-ctx.Done():
		o.t.Fatalf("timed out waiting for the stream to end; frames so far: %s", dump(o.seen))
	}
	for {
		select {
		case f := <-o.frames:
			o.seen = append(o.seen, f)
		default:
			return o.seen, err
		}
	}
}

// fold applies frames to v as a client does, failing on a gap or a
// duplicate in event cursors, or a snapshot whose cursor disagrees with its
// frame.
func fold(t *testing.T, v client.View, frames []wire.Frame) client.View {
	t.Helper()
	for _, f := range frames {
		switch {
		case f.Snapshot != nil:
			if f.Cursor != f.Snapshot.Cursor {
				t.Fatalf("snapshot frame cursor %d, snapshot cursor %d", f.Cursor, f.Snapshot.Cursor)
			}
		case f.Cursor != v.Cursor+1:
			t.Fatalf("event cursor %d follows %d; frames: %s", f.Cursor, v.Cursor, dump(frames))
		}
		v.Apply(f)
	}
	return v
}

func dump(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func release(ctx context.Context, t *testing.T, ch chan<- struct{}) {
	t.Helper()
	select {
	case ch <- struct{}{}:
	case <-ctx.Done():
		t.Fatal("timed out releasing the fixture's next step")
	}
}

func receive[T any](ctx context.Context, t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal("timed out waiting")
		var zero T
		return zero
	}
}

func wantOneStream(t *testing.T, f *somaFixture) {
	t.Helper()
	if posts, dispatches := f.counts(); posts != 1 || dispatches != 1 {
		t.Errorf("Soma saw %d stream POSTs and %d dispatches, want exactly 1 each", posts, dispatches)
	}
}

func wantEnded(t *testing.T, v client.View, runID, text, outcome string) {
	t.Helper()
	if v.RunID != runID || v.Status != wire.StatusEnded || v.Text != text || v.Result == nil || v.Result.Outcome != outcome {
		t.Errorf("view = %s, want run %s ended %q with text %q", dump(v), runID, outcome, text)
	}
}

func isText(text string) func(wire.Frame) bool {
	return func(f wire.Frame) bool {
		return f.Event != nil && f.Event.Kind == wire.EventText && f.Event.Text == text
	}
}

func eventsAfter(frames []wire.Frame, cursor uint64) []wire.Frame {
	var out []wire.Frame
	for _, f := range frames {
		if f.Event != nil && f.Cursor > cursor {
			out = append(out, f)
		}
	}
	return out
}

// setup serves a host over a scripted fixture that streams parts, one per
// release, then completes on one more release.
func setup(t *testing.T, opts hosted.Options, parts []string) (path string, f *somaFixture, gate chan struct{}) {
	t.Helper()
	gate = make(chan struct{})
	f = newSoma(t, scripted(parts, gate))
	path = filepath.Join(shortDir(t), "h.sock")
	opts.Run = hosted.Inference(f.config())
	serveHost(t, path, opts)
	return path, f, gate
}

func start(ctx context.Context, t *testing.T, c *client.Client, requestID, prompt string) wire.Snapshot {
	t.Helper()
	resp, err := c.Start(ctx, wire.StartRequest{RequestID: requestID, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Duplicate || resp.Run.RunID == "" {
		t.Fatalf("start = %s, want a new run", dump(resp))
	}
	return resp.Run
}

func TestTwoClientsObserveTheSameHostedInference(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"The ", "quick ", "brown ", "fox."}
	answer := strings.Join(parts, "")
	path, f, gate := setup(t, hosted.Options{}, parts)
	a, b := client.New(path), client.New(path)

	run := start(ctx, t, a, "req-shared", "tell me about the fox")
	oa := observe(ctx, t, a, run.RunID, client.Latest(), nil).connected(ctx)
	for _, p := range parts[:2] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
	}

	// B joins mid-stream and catches up from a snapshot.
	ob := observe(ctx, t, b, run.RunID, client.Latest(), nil)
	if first := ob.next(ctx); first.Snapshot == nil || first.Snapshot.Text != parts[0]+parts[1] || first.Snapshot.Status != wire.StatusActive {
		t.Fatalf("B's first frame = %s, want an active snapshot with %q", dump(first), parts[0]+parts[1])
	}
	for _, p := range parts[2:] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
		ob.untilText(ctx, p)
	}
	release(ctx, t, gate)

	framesA, errA := oa.end(ctx)
	framesB, errB := ob.end(ctx)
	if errA != nil || errB != nil {
		t.Fatalf("Observe: A %v, B %v", errA, errB)
	}
	wantEnded(t, fold(t, client.View{}, framesA), run.RunID, answer, "completed")
	wantEnded(t, fold(t, client.View{}, framesB), run.RunID, answer, "completed")
	wantOneStream(t, f)
}

func TestObserverResumesAfterDisconnectWithoutDuplicateWork(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"one ", "two ", "three ", "four ", "five ", "six"}
	answer := strings.Join(parts, "")
	const prompt = "count to six"
	path, f, gate := setup(t, hosted.Options{}, parts)
	a, b := client.New(path), client.New(path)

	run := start(ctx, t, a, "req-resume", prompt)
	oa := observe(ctx, t, a, run.RunID, client.Latest(), nil).connected(ctx)
	ob := observe(ctx, t, b, run.RunID, client.Latest(), isText(parts[1])).connected(ctx)
	for _, p := range parts[:2] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
	}
	before, err := ob.end(ctx)
	if !errors.Is(err, errStop) {
		t.Fatalf("B's first Observe = %v, want the deliberate disconnect", err)
	}
	seen := fold(t, client.View{}, before)
	last := before[len(before)-1].Cursor

	// The run continues while B is away.
	for _, p := range parts[2:4] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
	}

	// Resending the start reports the same run; a changed prompt conflicts.
	dup, err := a.Start(ctx, wire.StartRequest{RequestID: "req-resume", Prompt: prompt})
	if err != nil || !dup.Duplicate || dup.Run.RunID != run.RunID {
		t.Fatalf("resend = %s, %v; want a duplicate of %s", dump(dup), err, run.RunID)
	}
	if _, err := a.Start(ctx, wire.StartRequest{RequestID: "req-resume", Prompt: "something else"}); !client.IsCode(err, wire.CodeRequestConflict) {
		t.Fatalf("resend with another prompt = %v, want %s", err, wire.CodeRequestConflict)
	}

	ob2 := observe(ctx, t, b, run.RunID, client.After(last), nil)
	if first := ob2.next(ctx); first.Event == nil || first.Cursor != last+1 {
		t.Fatalf("first resumed frame = %s, want the event at cursor %d", dump(first), last+1)
	}
	for _, p := range parts[4:] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
	}
	release(ctx, t, gate)

	framesA, errA := oa.end(ctx)
	resumed, errB := ob2.end(ctx)
	if errA != nil || errB != nil {
		t.Fatalf("Observe: A %v, B %v", errA, errB)
	}
	if got, want := dump(resumed), dump(eventsAfter(framesA, last)); got != want {
		t.Errorf("B resumed with\n%s\nwant exactly the missing events\n%s", got, want)
	}
	wantEnded(t, fold(t, seen, resumed), run.RunID, answer, "completed")
	wantOneStream(t, f)
}

func TestResumeOutsideReplayWindowFallsBackToSnapshot(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
	answer := strings.Join(parts, "")
	path, f, gate := setup(t, hosted.Options{RetainEvents: 4}, parts)
	a, b := client.New(path), client.New(path)

	run := start(ctx, t, a, "req-window", "spell the alphabet")
	oa := observe(ctx, t, a, run.RunID, client.Latest(), nil).connected(ctx)
	ob := observe(ctx, t, b, run.RunID, client.Latest(), isText(parts[0])).connected(ctx)
	release(ctx, t, gate)
	oa.untilText(ctx, parts[0])
	before, err := ob.end(ctx)
	if !errors.Is(err, errStop) {
		t.Fatalf("B's first Observe = %v, want the deliberate disconnect", err)
	}
	seen := fold(t, client.View{}, before)
	last := before[len(before)-1].Cursor

	for _, p := range parts[1:] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
	}

	// Latest gives a fresh snapshot of the active run.
	latest := observe(ctx, t, b, run.RunID, client.Latest(), func(wire.Frame) bool { return true })
	if first := latest.next(ctx); first.Snapshot == nil || first.Snapshot.Text != answer || first.Snapshot.Status != wire.StatusActive || first.Snapshot.RunID != run.RunID {
		t.Fatalf("Latest first frame = %s, want an active snapshot with %q", dump(first), answer)
	}
	if _, latestErr := latest.end(ctx); !errors.Is(latestErr, errStop) {
		t.Fatalf("Latest Observe = %v", latestErr)
	}

	ob2 := observe(ctx, t, b, run.RunID, client.After(last), nil)
	first := ob2.next(ctx)
	if first.Snapshot == nil || first.Snapshot.Text != answer || first.Cursor <= last {
		t.Fatalf("first frame after an evicted cursor = %s, want a snapshot with %q past cursor %d", dump(first), answer, last)
	}
	release(ctx, t, gate)
	resumed, err := ob2.end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, seen, resumed), run.RunID, answer, "completed")
	if _, errA := oa.end(ctx); errA != nil {
		t.Fatal(errA)
	}
	wantOneStream(t, f)
}

// proxy forwards Unix socket connections to a host, so a test can break
// a client's connection or hold back the host's responses.
type proxy struct {
	path, target string
	ln           net.Listener
	hold         chan struct{} // nil, or responses wait until it is closed
	quit         chan struct{}

	mu       sync.Mutex
	conns    []net.Conn
	accepted int
}

func newProxy(t *testing.T, target string, hold chan struct{}) *proxy {
	t.Helper()
	p := &proxy{path: filepath.Join(shortDir(t), "p.sock"), target: target, hold: hold, quit: make(chan struct{})}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", p.path)
	if err != nil {
		t.Fatal(err)
	}
	p.ln = ln
	go p.serve()
	t.Cleanup(func() {
		close(p.quit)
		_ = ln.Close() // ends serve
		p.drop()
	})
	return p
}

func (p *proxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.pipe(c)
	}
}

func (p *proxy) pipe(c net.Conn) {
	var d net.Dialer
	u, err := d.DialContext(context.Background(), "unix", p.target)
	if err != nil {
		_ = c.Close() // the client sees the failure
		return
	}
	p.mu.Lock()
	p.conns = append(p.conns, c, u)
	p.accepted++
	p.mu.Unlock()
	closeBoth := func() { _, _ = c.Close(), u.Close() }
	go func() {
		_, _ = io.Copy(u, c)
		closeBoth()
	}()
	if p.hold != nil {
		select {
		case <-p.hold:
		case <-p.quit:
			closeBoth()
			return
		}
	}
	_, _ = io.Copy(c, u)
	closeBoth()
}

// drop breaks every connection through the proxy.
func (p *proxy) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close() // already closed is fine
	}
	p.conns = nil
}

func (p *proxy) connections() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.accepted
}

func TestFollowReconstructsTextAcrossABrokenConnection(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"alpha ", "beta ", "gamma ", "delta"}
	answer := strings.Join(parts, "")
	path, f, gate := setup(t, hosted.Options{}, parts)
	a := client.New(path)
	px := newProxy(t, path, nil)
	b := client.New(px.path)

	run := start(ctx, t, a, "req-follow", "list greek letters")
	oa := observe(ctx, t, a, run.RunID, client.Latest(), nil).connected(ctx)
	fb := follow(ctx, t, b, run.RunID, client.Latest()).connected(ctx)
	for _, p := range parts[:2] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
		fb.untilText(ctx, p)
	}
	px.drop()
	for _, p := range parts[2:] {
		release(ctx, t, gate)
		oa.untilText(ctx, p)
	}
	release(ctx, t, gate)

	frames, err := fb.end(ctx)
	if err != nil {
		t.Fatalf("Follow: %v", err)
	}
	if px.connections() < 2 {
		t.Fatalf("Follow made %d connections, want a reconnect after the break", px.connections())
	}
	folded := fold(t, client.View{}, frames)
	wantEnded(t, folded, run.RunID, answer, "completed")
	if dump(fb.view) != dump(folded) {
		t.Errorf("Follow returned %s, want %s", dump(fb.view), dump(folded))
	}
	if _, errA := oa.end(ctx); errA != nil {
		t.Fatal(errA)
	}
	wantOneStream(t, f)
}

func TestRunCompletesAfterStarterConnectionDrops(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"still ", "running"}
	answer := strings.Join(parts, "")
	path, f, gate := setup(t, hosted.Options{}, parts)
	px := newProxy(t, path, nil)
	starter, b := client.New(px.path), client.New(path)

	startCtx, cancelStart := context.WithCancel(ctx)
	run := start(startCtx, t, starter, "req-drop", "keep going")
	cancelStart()
	px.drop()

	ob := observe(ctx, t, b, run.RunID, client.Latest(), nil).connected(ctx)
	for _, p := range parts {
		release(ctx, t, gate)
		ob.untilText(ctx, p)
	}
	release(ctx, t, gate)
	frames, err := ob.end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, client.View{}, frames), run.RunID, answer, "completed")
	wantOneStream(t, f)
}

func TestStartAbandonedBeforeResponseResendFindsTheRun(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"found ", "it"}
	answer := strings.Join(parts, "")
	const prompt = "find the run"
	path, f, gate := setup(t, hosted.Options{}, parts)
	px := newProxy(t, path, make(chan struct{})) // never releases responses
	starter, b := client.New(px.path), client.New(path)

	startCtx, cancelStart := context.WithCancel(ctx)
	errc := make(chan error, 1)
	go func() {
		_, err := starter.Start(startCtx, wire.StartRequest{RequestID: "req-abandon", Prompt: prompt})
		errc <- err
	}()
	receive(ctx, t, f.dispatched) // the run reached Soma; its response is held back
	cancelStart()
	if err := receive(ctx, t, errc); !errors.Is(err, context.Canceled) {
		t.Fatalf("abandoned Start = %v, want context.Canceled", err)
	}

	dup, err := b.Start(ctx, wire.StartRequest{RequestID: "req-abandon", Prompt: prompt})
	if err != nil || !dup.Duplicate || dup.Run.RunID == "" {
		t.Fatalf("resend = %s, %v; want the existing run", dump(dup), err)
	}
	ob := observe(ctx, t, b, dup.Run.RunID, client.Latest(), nil).connected(ctx)
	for _, p := range parts {
		release(ctx, t, gate)
		ob.untilText(ctx, p)
	}
	release(ctx, t, gate)
	frames, err := ob.end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, client.View{}, frames), dup.Run.RunID, answer, "completed")
	wantOneStream(t, f)
}

func TestCancelFromAnotherClientEndsTheRunForEveryObserver(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	upstream := make(chan string, 1)
	f := newSoma(t, func(s *somaSession) {
		s.start()
		if !s.wait(gate) {
			return
		}
		s.text("partial ")
		how := s.awaitAbort()
		upstream <- how
		if how == "abort" {
			s.done("partial ", soma.StopAborted, &somawire.Error{Kind: "other", Message: "aborted"})
		}
	})
	path := filepath.Join(shortDir(t), "h.sock")
	serveHost(t, path, hosted.Options{Run: hosted.Inference(f.config())})
	a, b := client.New(path), client.New(path)

	run := start(ctx, t, a, "req-cancel", "write a long essay")
	oa := observe(ctx, t, a, run.RunID, client.Latest(), nil).connected(ctx)
	ob := observe(ctx, t, b, run.RunID, client.Latest(), nil).connected(ctx)
	release(ctx, t, gate)
	oa.untilText(ctx, "partial ")
	ob.untilText(ctx, "partial ")

	snap, err := b.Cancel(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.RunID != run.RunID || (snap.Status != wire.StatusStopping && snap.Status != wire.StatusEnded) {
		t.Errorf("cancel = %s, want the run stopping or ended", dump(snap))
	}
	if how := receive(ctx, t, upstream); how != "abort" && how != "request ended" {
		t.Errorf("Soma stream ended by %q, want an abort or the request ending", how)
	}

	framesA, errA := oa.end(ctx)
	framesB, errB := ob.end(ctx)
	if errA != nil || errB != nil {
		t.Fatalf("Observe: A %v, B %v", errA, errB)
	}
	wantEnded(t, fold(t, client.View{}, framesA), run.RunID, "partial ", "cancelled")
	wantEnded(t, fold(t, client.View{}, framesB), run.RunID, "partial ", "cancelled")

	final, err := a.Snapshot(ctx, run.RunID)
	if err != nil || final.Status != wire.StatusEnded || final.Result == nil || final.Result.Outcome != "cancelled" {
		t.Errorf("snapshot after cancel = %s, %v; want ended and cancelled", dump(final), err)
	}
	again, err := b.Cancel(ctx, run.RunID)
	if err != nil || again.Status != wire.StatusEnded {
		t.Errorf("repeated cancel = %s, %v; want the ended run", dump(again), err)
	}
	wantOneStream(t, f)
}

func TestHostRestartForgetsEphemeralRuns(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"gone"}
	gate := make(chan struct{})
	f := newSoma(t, scripted(parts, gate))
	path := filepath.Join(shortDir(t), "h.sock")
	opts := hosted.Options{Run: hosted.Inference(f.config())}
	first := serveHost(t, path, opts)
	c := client.New(path)

	run := start(ctx, t, c, "req-restart", "remember me")
	oc := observe(ctx, t, c, run.RunID, client.Latest(), nil)
	release(ctx, t, gate)
	release(ctx, t, gate)
	frames, observeErr := oc.end(ctx)
	if observeErr != nil {
		t.Fatal(observeErr)
	}
	wantEnded(t, fold(t, client.View{}, frames), run.RunID, "gone", "completed")
	cursor := frames[len(frames)-1].Cursor

	if err := first.stop(); err != nil {
		t.Fatalf("first host: %v", err)
	}
	if _, err := c.Snapshot(ctx, run.RunID); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("Snapshot while down = %v, want ErrUnavailable", err)
	}
	if err := c.Observe(ctx, run.RunID, client.After(cursor), func(wire.Frame) error { return nil }); !errors.Is(err, client.ErrUnavailable) {
		t.Errorf("Observe while down = %v, want ErrUnavailable", err)
	}

	serveHost(t, path, opts)
	if _, err := c.Snapshot(ctx, run.RunID); !client.IsCode(err, wire.CodeUnknownRun) {
		t.Errorf("Snapshot after restart = %v, want %s", err, wire.CodeUnknownRun)
	}
	replayed := 0
	err := c.Observe(ctx, run.RunID, client.After(cursor), func(wire.Frame) error { replayed++; return nil })
	if !client.IsCode(err, wire.CodeUnknownRun) || replayed != 0 {
		t.Errorf("Observe after restart = %v with %d frames, want %s and none", err, replayed, wire.CodeUnknownRun)
	}
	if _, err := c.Follow(ctx, run.RunID, client.After(cursor), func(wire.Frame) error { replayed++; return nil }); !client.IsCode(err, wire.CodeUnknownRun) || replayed != 0 {
		t.Errorf("Follow after restart = %v with %d frames, want %s and none", err, replayed, wire.CodeUnknownRun)
	}
	wantOneStream(t, f)
}

// rawGet returns the body of a 200 response from the host at sock.
func rawGet(ctx context.Context, t *testing.T, sock, path string) []byte {
	t.Helper()
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
	defer hc.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://host"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d %q, %v", path, resp.StatusCode, body, err)
	}
	return body
}

// wantNoSecrets fails when any captured output contains a secret.
func wantNoSecrets(t *testing.T, captured map[string]string, secrets ...string) {
	t.Helper()
	for name, out := range captured {
		for _, s := range secrets {
			if strings.Contains(out, s) {
				t.Errorf("%s contains %q: %s", name, s, out)
			}
		}
	}
}

func TestSecretsDoNotCrossTheSocket(t *testing.T) {
	const prompt = "prompt-sentinel-do-not-echo"
	parts := []string{"safe ", "answer"}

	t.Run("completed run", func(t *testing.T) {
		ctx := testCtx(t)
		path, f, gate := setup(t, hosted.Options{}, parts)
		c := client.New(path)
		resp, err := c.Start(ctx, wire.StartRequest{RequestID: "req-secret", Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		o := observe(ctx, t, c, resp.Run.RunID, client.Latest(), nil)
		for range len(parts) + 1 {
			release(ctx, t, gate)
		}
		frames, err := o.end(ctx)
		if err != nil {
			t.Fatal(err)
		}
		wantEnded(t, fold(t, client.View{}, frames), resp.Run.RunID, strings.Join(parts, ""), "completed")
		snap, err := c.Snapshot(ctx, resp.Run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		wantNoSecrets(t, map[string]string{
			"start response": dump(resp),
			"frames":         dump(frames),
			"snapshot":       dump(snap),
			"raw snapshot":   string(rawGet(ctx, t, path, "/v1/runs/"+resp.Run.RunID)),
			"raw events":     string(rawGet(ctx, t, path, "/v1/runs/"+resp.Run.RunID+"/events?after=0")),
		}, somaToken, f.srv.URL, strings.TrimPrefix(f.srv.URL, "http://"), prompt)
	})

	t.Run("upstream echoes a rejected token", func(t *testing.T) {
		ctx := testCtx(t)
		const leaked = "rejected-token-sentinel-not-a-secret"
		f := newSoma(t, func(*somaSession) { t.Error("an unauthorized stream reached the fixture") })
		cfg := f.config()
		cfg.Token = leaked
		path := filepath.Join(shortDir(t), "h.sock")
		serveHost(t, path, hosted.Options{Run: hosted.Inference(cfg)})
		c := client.New(path)
		resp, err := c.Start(ctx, wire.StartRequest{RequestID: "req-reject", Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		frames, err := observe(ctx, t, c, resp.Run.RunID, client.After(0), nil).end(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v := fold(t, client.View{}, frames)
		if v.Result == nil || v.Result.Outcome != "failed" || v.Result.Failure == nil || v.Result.Failure.Category != "auth" {
			t.Fatalf("result = %s, want a failed run with category auth", dump(v.Result))
		}
		snap, err := c.Snapshot(ctx, resp.Run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		wantNoSecrets(t, map[string]string{
			"start response": dump(resp),
			"frames":         dump(frames),
			"snapshot":       dump(snap),
			"raw snapshot":   string(rawGet(ctx, t, path, "/v1/runs/"+resp.Run.RunID)),
			"raw events":     string(rawGet(ctx, t, path, "/v1/runs/"+resp.Run.RunID+"/events?after=0")),
		}, leaked, somaToken, f.srv.URL, strings.TrimPrefix(f.srv.URL, "http://"), prompt)
		if posts, _ := f.counts(); posts != 0 {
			t.Errorf("Soma accepted %d stream POSTs with a rejected token", posts)
		}
	})
}

func TestListenedSocketAndDirectoryArePrivate(t *testing.T) {
	dir := filepath.Join(shortDir(t), "run") // missing: the host creates it
	path := filepath.Join(dir, "h.sock")
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Run: hosted.Inference(newSoma(t, scripted(nil, nil)).config())})
	if err != nil {
		t.Fatal(err)
	}
	sock, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if sock.Mode().Type() != fs.ModeSocket || sock.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v, want a socket with 0600", sock.Mode())
	}
	d, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsDir() || d.Mode().Perm() != 0o700 {
		t.Errorf("socket directory mode = %v, want a directory with 0700", d.Mode())
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("socket after Close: %v, want it removed", err)
	}
}

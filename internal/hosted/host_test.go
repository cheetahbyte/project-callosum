//go:build darwin || linux

package hosted

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

func TestStartAndReplayWholeRun(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})

	start := h.start("req-1", "hello", http.StatusCreated)
	if start.Duplicate {
		t.Error("a new run is reported as a duplicate")
	}
	s := start.Run
	if s.RunID != "run-1" || s.Cursor != 1 || s.Status != wire.StatusActive || s.Upstream != "up" || s.Model != "model" {
		t.Errorf("start snapshot = %+v", s)
	}
	f.emit(inference.Event{Kind: inference.EventState, State: inference.StateStreaming})
	f.text("Hel", "lo")
	f.complete()

	frames := h.collect("run-1", "?after=0")
	var kinds []wire.EventKind
	for i, fr := range frames {
		if fr.Event == nil || fr.Cursor != uint64(i+1) {
			t.Fatalf("frame %d = %+v, want event with cursor %d", i, fr, i+1)
		}
		kinds = append(kinds, fr.Event.Kind)
	}
	want := []wire.EventKind{wire.EventStarted, wire.EventState, wire.EventText, wire.EventText, wire.EventOutcome}
	if !reflect.DeepEqual(kinds, want) {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
	text, res := apply(t, "", 0, frames)
	if text != "Hello" || res == nil || res.Outcome != "completed" {
		t.Errorf("replay = %q, %+v", text, res)
	}

	snap := h.snapshot("run-1")
	if snap.Text != "Hello" || snap.Status != wire.StatusEnded || snap.State != "streaming" || snap.Cursor != 5 ||
		snap.Result == nil || snap.Result.Outcome != "completed" || snap.Result.UpstreamOutcome != "reported" {
		t.Errorf("snapshot = %+v", snap)
	}
}

func TestTwoObserversSeeIdenticalFrames(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)

	a, b := h.stream("run-1", "?after=0"), h.stream("run-1", "?after=0")
	firstA, firstB := a.mustNext(), b.mustNext()
	f.text("one ", "two ", "three")
	f.complete()

	framesA := append([]wire.Frame{firstA}, a.rest()...)
	framesB := append([]wire.Frame{firstB}, b.rest()...)
	if !reflect.DeepEqual(framesA, framesB) {
		t.Errorf("observers differ:\n%+v\n%+v", framesA, framesB)
	}
	if text, _ := apply(t, "", 0, framesA); text != "one two three" {
		t.Errorf("text = %q", text)
	}
}

func TestDuplicateStartReportsTheExistingRun(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})

	first := h.start("req-1", "hello", http.StatusCreated)
	again := h.start("req-1", "hello", http.StatusOK)
	if !again.Duplicate || again.Run.RunID != first.Run.RunID {
		t.Errorf("resend = %+v, want duplicate of %s", again, first.Run.RunID)
	}
	wantError(t, h.startResp("req-1", "something else"), http.StatusConflict, wire.CodeRequestConflict)

	f.complete()
	h.collect("run-1", "")
	ended := h.start("req-1", "hello", http.StatusOK)
	if !ended.Duplicate || ended.Run.Status != wire.StatusEnded {
		t.Errorf("resend after end = %+v", ended)
	}
	if n := f.calls.Load(); n != 1 {
		t.Errorf("RunFunc called %d times, want 1", n)
	}
}

func TestConcurrentDuplicateStartsCallRunOnce(t *testing.T) {
	f := newFake()
	f.begin = make(chan struct{})
	h := newHarness(t, Options{Run: f.run})

	const n = 8
	type answer struct {
		status int
		resp   wire.StartResponse
	}
	answers := make(chan answer, n)
	send := func() {
		resp := h.startResp("req-1", "hello")
		answers <- answer{resp.status, decode[wire.StartResponse](t, resp)}
	}
	go send()
	recv(t, f.entered) // the first start is reserved and its run has not started
	for range n - 1 {
		go send()
	}
	close(f.begin)

	created := 0
	for range n {
		a := recv(t, answers)
		switch {
		case a.status == http.StatusCreated && !a.resp.Duplicate:
			created++
		case a.status == http.StatusOK && a.resp.Duplicate:
		default:
			t.Errorf("answer = %+v", a)
		}
		if a.resp.Run.RunID != "run-1" {
			t.Errorf("run ID = %q", a.resp.Run.RunID)
		}
	}
	if created != 1 || f.calls.Load() != 1 {
		t.Errorf("created %d runs with %d RunFunc calls, want 1 and 1", created, f.calls.Load())
	}
}

func TestRejectedInputReleasesTheRequestID(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})

	e := wantError(t, h.startResp("req-1", "reject this"), http.StatusBadRequest, wire.CodeInvalidRequest)
	if e.Message != "the prompt was rejected" {
		t.Errorf("message = %q, want the InputError's", e.Message)
	}
	got := h.start("req-1", "corrected", http.StatusCreated)
	if got.Duplicate || got.Run.RunID != "run-2" {
		t.Errorf("corrected resend = %+v", got)
	}
}

func TestStarterDisconnectDoesNotCancelTheRun(t *testing.T) {
	f := newFake()
	f.begin = make(chan struct{})
	h := newHarness(t, Options{Run: f.run})

	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://host/v1/runs", strings.NewReader(string(startBody("req-1", "hello"))))
	if err != nil {
		t.Fatal(err)
	}
	failed := make(chan error, 1)
	go func() {
		resp, err := h.client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		failed <- err
	}()
	recv(t, f.entered)
	cancel()
	if err := recv(t, failed); !errors.Is(err, context.Canceled) {
		t.Fatalf("starter error = %v, want cancellation", err)
	}
	close(f.begin)

	again := h.start("req-1", "hello", http.StatusOK)
	if !again.Duplicate || again.Run.RunID != "run-1" {
		t.Errorf("resend = %+v", again)
	}
	f.text("still here")
	f.complete()
	text, res := apply(t, "", 0, h.collect("run-1", "?after=0"))
	if text != "still here" || res.Outcome != "completed" {
		t.Errorf("run = %q, %+v", text, res)
	}
}

func TestObserverDisconnectDoesNotCancelTheRun(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)

	s := h.stream("run-1", "?after=0")
	s.mustNext()
	s.close()

	f.text("a", "b")
	f.complete()
	text, res := apply(t, "", 0, h.collect("run-1", "?after=0"))
	if text != "ab" || res.Outcome != "completed" {
		t.Errorf("run = %q, %+v", text, res)
	}
}

func TestResumeAfterCursorReplaysTheRest(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)
	for i := range 10 {
		f.text(fmt.Sprintf("[%d]", i))
	}
	f.complete()
	all := h.collect("run-1", "?after=0")
	full, _ := apply(t, "", 0, all)

	last := all[len(all)-1].Cursor
	for n := uint64(0); n < last; n++ {
		frames := h.collect("run-1", fmt.Sprintf("?after=%d", n))
		if frames[0].Event == nil || frames[0].Cursor != n+1 || frames[len(frames)-1].Cursor != last {
			t.Fatalf("after=%d: frames %d..%d, first %+v", n, frames[0].Cursor, frames[len(frames)-1].Cursor, frames[0])
		}
		prefix, _ := apply(t, "", 0, all[:n])
		if text, _ := apply(t, prefix, n, frames); text != full {
			t.Errorf("after=%d reconstructs %q, want %q", n, text, full)
		}
	}
}

func TestResumeOutsideTheWindowStartsWithASnapshot(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run, RetainEvents: 4})
	h.start("req-1", "hello", http.StatusCreated)
	var want strings.Builder
	for i := range 20 {
		part := fmt.Sprintf("<%d>", i)
		want.WriteString(part)
		f.text(part)
	}

	s := h.stream("run-1", "?after=2")
	first := s.mustNext()
	if first.Snapshot == nil || first.Cursor != 21 || first.Snapshot.Text != want.String() || first.Snapshot.Status != wire.StatusActive {
		t.Fatalf("first frame = %+v, want an active snapshot at 21", first)
	}
	for i := 20; i < 25; i++ {
		part := fmt.Sprintf("<%d>", i)
		want.WriteString(part)
		f.text(part)
	}
	f.complete()
	text, res := apply(t, "", 0, append([]wire.Frame{first}, s.rest()...))
	if text != want.String() || res == nil || res.Outcome != "completed" {
		t.Errorf("reconstructed %q, %+v; want %q", text, res, want.String())
	}
}

func TestObserveWithoutCursorStartsWithASnapshot(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)
	f.text("ab", "cd")

	s := h.stream("run-1", "")
	first := s.mustNext()
	if first.Snapshot == nil || first.Cursor != 3 || first.Snapshot.Text != "abcd" {
		t.Fatalf("first frame = %+v, want a snapshot at 3", first)
	}
	f.text("ef")
	f.complete()
	rest := s.rest()
	if rest[0].Event == nil || rest[0].Cursor != 4 {
		t.Errorf("after the snapshot = %+v, want event 4", rest[0])
	}
	if text, _ := apply(t, "", 0, append([]wire.Frame{first}, rest...)); text != "abcdef" {
		t.Errorf("text = %q", text)
	}
}

func TestObservingAnEndedRunEnds(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)
	f.text("done")
	f.complete()
	h.collect("run-1", "?after=0")

	for _, q := range []string{"", "?after=3", "?after=99"} {
		frames := h.collect("run-1", q)
		if len(frames) != 1 || frames[0].Snapshot == nil || frames[0].Snapshot.Text != "done" || frames[0].Cursor != 3 {
			t.Errorf("%q: frames = %+v, want one ended snapshot", q, frames)
		}
	}
	frames := h.collect("run-1", "?after=2")
	if len(frames) != 1 || frames[0].Event == nil || frames[0].Event.Kind != wire.EventOutcome {
		t.Errorf("after=2: frames = %+v, want the outcome", frames)
	}
}

func TestStalledObserverBlocksNeitherTheRunNorOthers(t *testing.T) {
	synctest.Test(t, testStalledObserver)
}

func testStalledObserver(t *testing.T) {
	const parts, size = 4000, 1024
	release, returned := make(chan struct{}), make(chan struct{})
	run := func(ctx context.Context, _ string, obs inference.Observer) (inference.Result, error) {
		defer close(returned)
		info := inference.RunInfo{RunID: "big"}
		obs(inference.Event{Kind: inference.EventStarted, Run: info})
		select {
		case <-release:
		case <-ctx.Done():
			return inference.Result{}, ctx.Err()
		}
		chunk := strings.Repeat("x", size)
		for range parts {
			obs(inference.Event{Kind: inference.EventText, Text: chunk})
		}
		return inference.Result{RunInfo: info, Outcome: inference.OutcomeCompleted}, nil
	}
	const writeTimeout = 100 * time.Millisecond
	// With virtual time, suite load cannot spend the write deadline.
	// Both clients still exercise the real HTTP server and net.Conn deadlines.
	h, listener := newPipeHarness(t, Options{Run: run, WriteTimeout: writeTimeout})
	h.start("req-1", "hello", http.StatusCreated)

	// A client that reads the response head and first frame, then stops.
	stalled, err := listener.dial(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stalled.Close() }()
	if _, err = io.WriteString(stalled, "GET /v1/runs/big/events?after=0 HTTP/1.1\r\nHost: host\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(stalled)
	for {
		line, readErr := br.ReadString('\n')
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.Contains(line, `"started"`) {
			break
		}
	}

	healthy := h.stream("big", "?after=0")
	healthy.mustNext()
	close(release)
	recv(t, returned) // the run's observer never waited on a client

	text, res := apply(t, "", 1, healthy.rest())
	if len(text) != parts*size || res == nil || res.Outcome != "completed" {
		t.Errorf("healthy observer got %d bytes, %+v; want %d", len(text), res, parts*size)
	}

	if err = stalled.SetReadDeadline(time.Now().Add(waitLimit)); err != nil {
		t.Fatal(err)
	}
	// Let the blocked write reach its deadline before reading again.
	synctest.Sleep(writeTimeout)
	n, err := io.Copy(io.Discard, br)
	if err != nil && !errors.Is(err, net.ErrClosed) && !isReset(err) {
		t.Fatalf("stalled client read: %v", err)
	}
	if n >= parts*size {
		t.Errorf("stalled client received %d bytes; it should have been dropped", n)
	}
}

func isReset(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && !ne.Timeout()
}

func TestCancelStopsTheRun(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)
	s := h.stream("run-1", "?after=0")
	s.mustNext()

	// The run may settle before the cancel response is built, so the reply
	// reports either the accepted cancellation or its outcome.
	switch snap := h.cancel("run-1"); {
	case snap.Status == wire.StatusStopping:
	case snap.Status == wire.StatusEnded && snap.Result != nil && snap.Result.Outcome == "cancelled":
	default:
		t.Errorf("cancel = %+v, want stopping or ended as cancelled", snap)
	}
	text, res := apply(t, "", 1, s.rest())
	if text != "" || res == nil || res.Outcome != "cancelled" {
		t.Errorf("outcome = %q, %+v", text, res)
	}
	if snap := h.cancel("run-1"); snap.Status != wire.StatusEnded || snap.Result.Outcome != "cancelled" {
		t.Errorf("second cancel = %+v", snap)
	}
}

func TestBusyWhenTooManyRunsAreActive(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run, MaxActive: 1})
	h.start("req-1", "hello", http.StatusCreated)
	wantError(t, h.startResp("req-2", "hello"), http.StatusTooManyRequests, wire.CodeBusy)

	f.complete()
	h.collect("run-1", "")
	h.start("req-2", "hello", http.StatusCreated)
}

func TestUnknownRunsAndEndpoints(t *testing.T) {
	h := newHarness(t, Options{Run: newFake().run})
	wantError(t, h.do(http.MethodGet, "/v1/runs/nope", nil), http.StatusNotFound, wire.CodeUnknownRun)
	wantError(t, h.do(http.MethodGet, "/v1/runs/nope/events", nil), http.StatusNotFound, wire.CodeUnknownRun)
	wantError(t, h.do(http.MethodPost, "/v1/runs/nope/cancel", nil), http.StatusNotFound, wire.CodeUnknownRun)
	wantError(t, h.do(http.MethodDelete, "/v1/runs", nil), http.StatusNotFound, wire.CodeInvalidRequest)
	wantError(t, h.do(http.MethodGet, "/other", nil), http.StatusNotFound, wire.CodeInvalidRequest)
}

func TestInvalidRequestsAreRefused(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run, MaxTimeout: time.Minute, DefaultTimeout: time.Second})
	cases := map[string]string{
		"missing request ID":  `{"prompt":"hi"}`,
		"request ID space":    `{"request_id":"a b","prompt":"hi"}`,
		"request ID too long": `{"request_id":"` + strings.Repeat("a", 129) + `","prompt":"hi"}`,
		"blank prompt":        `{"request_id":"r","prompt":" \n"}`,
		"unknown field":       `{"request_id":"r","prompt":"hi","model":"x"}`,
		"negative timeout":    `{"request_id":"r","prompt":"hi","timeout_ms":-1}`,
		"timeout over max":    `{"request_id":"r","prompt":"hi","timeout_ms":60001}`,
		"trailing data":       `{"request_id":"r","prompt":"hi"} {}`,
		"not JSON":            `hello`,
		"over 1 MiB":          `{"request_id":"r","prompt":"` + strings.Repeat("a", 1<<20) + `"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			wantError(t, h.do(http.MethodPost, "/v1/runs", []byte(body)), http.StatusBadRequest, wire.CodeInvalidRequest)
		})
	}
	h.start(strings.Repeat("a", 128), "hi", http.StatusCreated)
	for _, after := range []string{"abc", "-1", "", "1.5", "18446744073709551616"} {
		wantError(t, h.do(http.MethodGet, "/v1/runs/run-1/events?after="+after, nil), http.StatusBadRequest, wire.CodeInvalidRequest)
	}
	if n := f.calls.Load(); n != 1 {
		t.Errorf("RunFunc called %d times, want 1", n)
	}
}

func TestOldestEndedRunsAreEvicted(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: f.run, RetainRuns: 2})
	for i := 1; i <= 3; i++ {
		h.start(fmt.Sprintf("req-%d", i), "hello", http.StatusCreated)
		f.complete()
		h.collect(fmt.Sprintf("run-%d", i), "")
	}
	wantError(t, h.do(http.MethodGet, "/v1/runs/run-1", nil), http.StatusNotFound, wire.CodeUnknownRun)
	h.snapshot("run-2")
	h.snapshot("run-3")

	// The evicted run's request ID is forgotten with it.
	if got := h.start("req-1", "hello", http.StatusCreated); got.Run.RunID != "run-4" {
		t.Errorf("resend after eviction = %+v", got)
	}
}

func TestShutdownCancelsRunsAndRemovesTheSocket(t *testing.T) {
	f := newFake()
	f.hold = make(chan struct{})
	h := newHarness(t, Options{Run: f.run})
	h.start("req-1", "hello", http.StatusCreated)
	f.text("partial")
	s := h.stream("run-1", "?after=0")
	s.mustNext()

	served := make(chan error, 1)
	go func() { served <- h.shutdown() }()
	recv(t, f.stopped)
	wantError(t, h.startResp("req-2", "hello"), http.StatusServiceUnavailable, wire.CodeShuttingDown)
	if snap := h.snapshot("run-1"); snap.Status != wire.StatusStopping {
		t.Errorf("status during shutdown = %q, want stopping", snap.Status)
	}
	close(f.hold)

	text, res := apply(t, "", 1, s.rest())
	if text != "partial" || res == nil || res.Outcome != "cancelled" {
		t.Errorf("observer saw %q, %+v", text, res)
	}
	if err := recv(t, served); err != nil {
		t.Errorf("Serve = %v", err)
	}
	if _, err := os.Lstat(h.path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket after shutdown: %v", err)
	}
	again, err := Listen(Options{SocketPath: h.path, Run: f.run})
	if err != nil {
		t.Fatalf("Listen after shutdown: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Error(err)
	}
}

func TestBrokenRunFuncsEndInAGenericFailure(t *testing.T) {
	cases := map[string]RunFunc{
		"panic after start": func(_ context.Context, _ string, obs inference.Observer) (inference.Result, error) {
			obs(inference.Event{Kind: inference.EventStarted, Run: inference.RunInfo{RunID: "x"}})
			obs(inference.Event{Kind: inference.EventText, Text: "par"})
			panic("secret internal detail")
		},
		"error after start": func(_ context.Context, _ string, obs inference.Observer) (inference.Result, error) {
			obs(inference.Event{Kind: inference.EventStarted, Run: inference.RunInfo{RunID: "x"}})
			obs(inference.Event{Kind: inference.EventText, Text: "par"})
			return inference.Result{}, errors.New("secret internal detail")
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Options{Run: run})
			h.start("req-1", "hello", http.StatusCreated)
			text, res := apply(t, "", 0, h.collect("x", "?after=0"))
			if text != "par" || res == nil || res.Outcome != "failed" || !res.Partial || res.Failure == nil ||
				res.Failure.Category != "provider" || strings.Contains(res.Failure.Message, "secret") {
				t.Errorf("run = %q, %+v (failure %+v)", text, res, res.Failure)
			}
		})
	}
}

func TestRunFuncThatFailsBeforeStarting(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	run := func(_ context.Context, _ string, _ inference.Observer) (inference.Result, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1:
			panic("secret internal detail")
		case 2:
			return inference.Result{}, errors.New("secret internal detail")
		case 3:
			return inference.Result{Outcome: inference.OutcomeCompleted}, nil // no run ID
		default:
			// Started without an event: the Result names the run.
			return inference.Result{
				RunInfo: inference.RunInfo{RunID: "late"}, Outcome: inference.OutcomeCompleted,
				Text: "whole answer", Unstreamed: "whole answer",
			}, nil
		}
	}
	h := newHarness(t, Options{Run: run})
	e := wantError(t, h.startResp("req-1", "hello"), http.StatusInternalServerError, wire.CodeInternal)
	e2 := wantError(t, h.startResp("req-1", "hello"), http.StatusBadRequest, wire.CodeInvalidRequest)
	wantError(t, h.startResp("req-1", "hello"), http.StatusInternalServerError, wire.CodeInternal)
	for _, msg := range []string{e.Message, e2.Message} {
		if strings.Contains(msg, "secret") {
			t.Errorf("message %q leaks the error", msg)
		}
	}

	got := h.start("req-1", "hello", http.StatusCreated)
	if got.Run.RunID != "late" {
		t.Fatalf("start = %+v", got)
	}
	frames := h.collect("late", "?after=0")
	text, res := apply(t, "", 0, frames)
	if frames[0].Event.Kind != wire.EventStarted || text != "whole answer" || res.Outcome != "completed" {
		t.Errorf("frames = %+v", frames)
	}
}

func TestHostDefaultRunHasNoDeadline(t *testing.T) {
	f := newFake()
	h := newHarness(t, Options{Run: func(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error) {
		if _, ok := ctx.Deadline(); ok {
			t.Error("host supplied an unrequested deadline")
		}
		return f.run(ctx, prompt, obs)
	}})
	h.start("req-1", "hello", http.StatusCreated)
	f.complete()
	h.collect("run-1", "?after=0")
}

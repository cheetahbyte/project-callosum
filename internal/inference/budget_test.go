package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Explicit caps for the limit-boundary tests.
const (
	maxRequests = 8
	maxCalls    = 16
)

// listReplies returns n tool-use replies of one list call each, then a
// final reply.
func listReplies(n int) []soma.Message {
	var replies []soma.Message
	for i := range n {
		replies = append(replies, toolReply("", callBlock(fmt.Sprintf("call-%d", i), "list", `{"path":"."}`)))
	}
	return append(replies, reply("Done.", soma.StopEnd, nil))
}

func TestBatchUsesRemainingRunBudget(t *testing.T) {
	batch := func(n, count int) soma.Message {
		var calls []soma.Block
		for i := range count {
			calls = append(calls, callBlock(fmt.Sprintf("call-%d-%d", n, i), "shell", `{"command":"pwd"}`))
		}
		return toolReply("", calls...)
	}
	for _, limit := range []int{0, 13, 12} {
		t.Run(fmt.Sprintf("max-calls-%d", limit), func(t *testing.T) {
			f := newFixture(t, scripted(batch(1, 4), batch(2, 4), batch(3, 5), reply("Done.", soma.StopEnd, nil)))
			cfg := f.config()
			cfg.Budget.MaxCalls = limit
			h := &handler{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := runAgent(ctx, cfg, "inspect", nil, h.call)
			if err != nil {
				t.Fatal(err)
			}
			if limit == 12 {
				if res.Outcome != OutcomeFailed || res.Failure == nil || res.Failure.Category != FailLimit || len(h.invocations()) != 8 {
					t.Fatalf("expected refusal before starting the five-call batch: %+v", res)
				}
				return
			}
			if res.Outcome != OutcomeCompleted || res.Text != "Done." || len(h.invocations()) != 13 {
				t.Fatalf("expected 13 calls and final answer, got %d calls: %+v", len(h.invocations()), res)
			}
		})
	}
}

func TestBudgetRaisesTheRequestLimit(t *testing.T) {
	f := newFixture(t, scripted(listReplies(10)...))
	cfg := f.config()
	cfg.Budget = Budget{MaxRequests: 12, MaxCalls: 40}
	h := &handler{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, cfg, "go", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Requests != 11 || res.ToolCalls != 10 || res.Text != "Done." {
		t.Fatalf("result = %+v failure=%+v", res, res.Failure)
	}
	if n := len(h.invocations()); n != 10 {
		t.Fatalf("dispatched %d calls", n)
	}
}

func TestDefaultBudgetDoesNotLimitRequestsOrCalls(t *testing.T) {
	f := newFixture(t, scripted(listReplies(18)...))
	h := &handler{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, f.config(), "go", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Requests != 19 || res.ToolCalls != 18 || res.Text != "Done." {
		t.Fatalf("result = %+v failure=%+v", res, res.Failure)
	}
	if n := len(h.invocations()); n != 18 {
		t.Fatalf("dispatched %d calls", n)
	}
}

func TestSmallBudgetStopsBeforeUnusableWork(t *testing.T) {
	t.Run("requests", func(t *testing.T) {
		f := newFixture(t, scripted(listReplies(5)...))
		cfg := f.config()
		cfg.Budget = Budget{MaxRequests: 2}
		h := &handler{}
		ctx, _ := deadlineCtx(t, 5*time.Second)
		res, err := runAgent(ctx, cfg, "go", nil, h.call)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.Requests != 2 ||
			res.Failure.Message != "the model did not finish within 2 requests" {
			t.Fatalf("result = %+v failure=%+v", res, res.Failure)
		}
		// Only the first batch had a follow-up request; the second never runs.
		if n := len(h.invocations()); n != 1 {
			t.Fatalf("dispatched %d calls, want 1", n)
		}
		if _, posts, _ := f.counts(); posts != 2 {
			t.Fatalf("posts = %d", posts)
		}
	})
	t.Run("calls", func(t *testing.T) {
		pair := func(r int) soma.Message {
			return toolReply("",
				callBlock(fmt.Sprintf("call-%d-a", r), "list", `{"path":"."}`),
				callBlock(fmt.Sprintf("call-%d-b", r), "list", `{"path":"."}`))
		}
		f := newFixture(t, scripted(pair(0), pair(1), reply("Done.", soma.StopEnd, nil)))
		cfg := f.config()
		cfg.Budget = Budget{MaxCalls: 3}
		h := &handler{}
		ctx, _ := deadlineCtx(t, 5*time.Second)
		res, err := runAgent(ctx, cfg, "go", nil, h.call)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.ToolCalls != 2 ||
			res.Failure.Message != "the model asked for more than 3 tool calls in total" {
			t.Fatalf("result = %+v failure=%+v", res, res.Failure)
		}
		if n := len(h.invocations()); n != 2 {
			t.Fatalf("dispatched %d calls, want 2", n)
		}
	})
}

func TestNegativeBudgetStartsNoRun(t *testing.T) {
	for name, b := range map[string]Budget{"requests": {MaxRequests: -1}, "calls": {MaxCalls: -1}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, scripted(listReplies(0)...))
			cfg := f.config()
			cfg.Budget = b
			rec := &recorder{}
			h := &handler{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			runs := map[string]func() error{
				"native": func() error { _, err := runAgent(ctx, cfg, "go", rec.observe, h.call); return err },
				"durable": func() error {
					_, err := RunDurable(ctx, cfg, "go", rec.observe, Durable{RunID: "r", Call: h.call, Recorder: newFakeStore()})
					return err
				},
			}
			for run, start := range runs {
				var ie *InputError
				if err := start(); !errors.As(err, &ie) || ie.Field != "budget" || strings.Contains(ie.Message, "-1") {
					t.Fatalf("%s: err = %v", run, err)
				}
			}
			if n, _, _ := f.counts(); n != 0 || len(rec.all()) != 0 || len(h.invocations()) != 0 {
				t.Fatalf("requests=%d events=%v calls=%v", n, rec.all(), h.invocations())
			}
		})
	}
}

func TestTextRunsIgnoreTheBudget(t *testing.T) {
	f := newFixture(t, scripted(reply("Hi.", soma.StopEnd, nil)))
	cfg := f.config()
	cfg.Budget = Budget{MaxRequests: -1}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := Run(ctx, cfg, "go", nil)
	if err != nil || res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

func TestShellTimeoutMaximumIs1800(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "shell", `{"command":"x","timeout_seconds":1800}`),
			callBlock("call-2", "shell", `{"command":"x","timeout_seconds":1801}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := &handler{fn: shellReply(`{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":false}`)}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, f.config(), "go", nil, h.call)
	if err != nil || res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	want := []invocation{{"shell", `{"command":"x","timeout_seconds":1800}`}}
	if got := h.invocations(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("invocations = %v", got)
	}
	rejected := f.bodies[1].Request.Messages[3]
	if rejected.CallID != "call-2" || !rejected.IsError || rejected.Text() != `invalid arguments: "timeout_seconds" must be an integer from 1 to 1800` {
		t.Fatalf("rejected result = %+v %q", rejected, rejected.Text())
	}
}

// shortProgress makes running handler calls report every few milliseconds
// for the rest of the test. Tests using it must not run in parallel.
func shortProgress(t *testing.T) {
	t.Helper()
	old := toolProgressInterval
	toolProgressInterval = 5 * time.Millisecond
	t.Cleanup(func() { toolProgressInterval = old })
}

// progressGate is an observer that closes twoRunning once two ToolRunning
// events arrived and thirdRunning once a third did.
type progressGate struct {
	rec                      recorder
	running                  int
	twoRunning, thirdRunning chan struct{}
}

func newProgressGate() *progressGate {
	return &progressGate{twoRunning: make(chan struct{}), thirdRunning: make(chan struct{})}
}

func (g *progressGate) observe(e Event) {
	g.rec.observe(e)
	if e.Kind != EventTool || e.Tool.Phase != ToolRunning {
		return
	}
	// Observer calls are serialized, so running needs no lock.
	g.running++
	switch g.running {
	case 2:
		close(g.twoRunning)
	case 3:
		close(g.thirdRunning)
	}
}

// assertProgressOrder checks the events of the single tool operation:
// started, at least two running with increasing Elapsed, finished, and
// nothing about it (nor any state change) in between or after.
func assertProgressOrder(t *testing.T, events []Event, name string) ToolInfo {
	t.Helper()
	var tools []ToolInfo
	inTool := false
	for _, e := range events {
		switch {
		case e.Kind == EventTool:
			tools = append(tools, e.Tool)
			inTool = e.Tool.Phase != ToolFinished
		case e.Kind == EventState && inTool && e.State != StateStopping:
			t.Fatalf("state %s during the tool call", e.State)
		}
	}
	if len(tools) < 4 || tools[0].Phase != ToolStarted || tools[len(tools)-1].Phase != ToolFinished {
		t.Fatalf("tool events = %+v", tools)
	}
	first := tools[0]
	var last time.Duration
	for _, ti := range tools[1 : len(tools)-1] {
		if ti.Phase != ToolRunning || ti.OperationID != first.OperationID || ti.RequestID != first.RequestID || ti.Name != name ||
			ti.Elapsed <= last || ti.Outcome != "" {
			t.Fatalf("running event %+v after elapsed %v; started %+v", ti, last, first)
		}
		last = ti.Elapsed
	}
	finished := tools[len(tools)-1]
	if finished.OperationID != first.OperationID || finished.Elapsed < last {
		t.Fatalf("finished %+v", finished)
	}
	return finished
}

// slowFollowUp is scripted, but holds each request after the first for a
// few progress intervals, so that a timer outliving its call would emit
// while the run is still open.
func slowFollowUp(replies ...soma.Message) func(s *session) {
	next := scripted(replies...)
	return func(s *session) {
		s.f.mu.Lock()
		n := s.f.streamPosts
		s.f.mu.Unlock()
		if n > 1 {
			time.Sleep(4 * toolProgressInterval)
		}
		next(s)
	}
}

func TestRunningCallReportsProgressUntilItFinishes(t *testing.T) {
	shortProgress(t)
	f := newFixture(t, slowFollowUp(
		toolReply("", callBlock("call-1", "read", `{"path":"a"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	g := newProgressGate()
	h := &handler{fn: func(context.Context, string, json.RawMessage) (string, error) {
		<-g.twoRunning
		return "ok", nil
	}}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, f.config(), "go", g.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 1 || res.Requests != 2 {
		t.Fatalf("result = %+v", res)
	}
	time.Sleep(4 * toolProgressInterval) // a stray timer would emit by now
	if fin := assertProgressOrder(t, g.rec.all(), "read"); fin.Outcome != ToolOK {
		t.Fatalf("finished %+v", fin)
	}
}

func TestRefusedAndQuickCallsReportNoProgress(t *testing.T) {
	shortProgress(t)
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "read", `{"path":"/etc/passwd"}`),
			callBlock("call-2", "nope", `{}`),
			callBlock("call-3", "read", `{"path":"a"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	rec := &recorder{}
	h := &handler{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	if _, err := runAgent(ctx, f.config(), "go", rec.observe, h.call); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * toolProgressInterval)
	for _, ti := range toolEvents(rec) {
		if ti.Phase == ToolRunning {
			t.Fatalf("unexpected running event %+v", ti)
		}
	}
}

func TestCancelWhileCallRunsEndsProgress(t *testing.T) {
	shortProgress(t)
	f := newFixture(t, scripted(toolReply("", callBlock("call-1", "shell", `{"command":"sleep"}`))))
	g := newProgressGate()
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	h := &handler{fn: func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
		<-g.twoRunning
		cancel()
		<-g.thirdRunning // still reported while the cancelled call settles
		return "", ctx.Err()
	}}
	res, err := runAgent(ctx, f.config(), "go", g.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}
	time.Sleep(4 * toolProgressInterval)
	if fin := assertProgressOrder(t, g.rec.all(), "shell"); fin.Outcome != ToolCancelled {
		t.Fatalf("finished %+v", fin)
	}
}

func TestDurableRecordsALongCallOnce(t *testing.T) {
	shortProgress(t)
	f := newFixture(t, slowFollowUp(
		toolReply("", callBlock("call-1", "shell", `{"command":"go test","timeout_seconds":1800}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	g := newProgressGate()
	inner := handlerFor(s)
	h := &handler{fn: func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		<-g.twoRunning
		return inner.call(ctx, name, args)
	}}

	res := runDurable(t, f, Durable{RunID: "run-long", Call: h.call, Recorder: s}, g.observe)

	if res.Outcome != OutcomeCompleted || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 shell allowed path=",
		"call shell",
		"finish-op shell allowed ok dispatched=true shell=exited exit=0 changed=",
		"begin-request 2",
		"finish-request completed reported stop usage=nil",
	})
	assertProgressOrder(t, g.rec.all(), "shell")
}

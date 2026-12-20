package inference

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// fakeStore is a Recorder that logs every call, together with handler calls
// noted through it, and can fail or run a hook at a chosen step such as
// "begin-op 2" (the second BeginOperation).
type fakeStore struct {
	mu      sync.Mutex
	log     []string
	counts  map[string]int
	failAt  string
	steerAt string // this step records nothing and reports pending steering
	hooks   map[string]func()
	starts  []RequestStart
	reqEnds []RequestEnd
	intents []OperationIntent
	opEnds  []OperationEnd
	// cancelledCtx is set when any call received a cancelled context.
	cancelledCtx bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{counts: map[string]int{}, hooks: map[string]func(){}}
}

func (s *fakeStore) step(ctx context.Context, kind, entry string, keep func()) error {
	s.mu.Lock()
	s.counts[kind]++
	key := fmt.Sprintf("%s %d", kind, s.counts[kind])
	s.log = append(s.log, entry)
	keep()
	if ctx.Err() != nil {
		s.cancelledCtx = true
	}
	hook, fail := s.hooks[key], s.failAt == key
	if s.steerAt == key {
		s.log = s.log[:len(s.log)-1]
		s.intents = s.intents[:len(s.intents)-1]
		s.mu.Unlock()
		return fmt.Errorf("fake: %w", ErrSteered)
	}
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	if fail {
		return errors.New("disk full")
	}
	return nil
}

func usageText(u *Usage) string {
	if u == nil {
		return "nil"
	}
	return fmt.Sprintf("%d/%d", u.Input, u.Output)
}

func (s *fakeStore) BeginRequest(ctx context.Context, r RequestStart) error {
	return s.step(ctx, "begin-request", fmt.Sprintf("begin-request %d", r.Number), func() { s.starts = append(s.starts, r) })
}

func (s *fakeStore) FinishRequest(ctx context.Context, r RequestEnd) error {
	entry := fmt.Sprintf("finish-request %s %s %s usage=%s", r.Outcome, r.Upstream, r.FinishReason, usageText(r.Usage))
	return s.step(ctx, "finish-request", entry, func() { s.reqEnds = append(s.reqEnds, r) })
}

func (s *fakeStore) BeginOperation(ctx context.Context, o OperationIntent) error {
	entry := fmt.Sprintf("begin-op %s %s %s path=%s", o.CallID, o.Name, o.Decision, o.Path)
	if o.Parent != "" { // a nested call's ID is generated
		entry = fmt.Sprintf("begin-op nested %d %s %s", o.Position, o.Name, o.Decision)
	}
	return s.step(ctx, "begin-op", entry, func() { s.intents = append(s.intents, o) })
}

func (s *fakeStore) FinishOperation(ctx context.Context, o OperationEnd) error {
	code := "nil"
	if o.ExitCode != nil {
		code = fmt.Sprint(*o.ExitCode)
	}
	entry := fmt.Sprintf("finish-op %s %s %s dispatched=%v shell=%s exit=%s changed=%s", o.Name, o.Decision, o.Outcome, o.Dispatched, o.ShellStatus, code, o.ChangedPath)
	return s.step(ctx, "finish-op", entry, func() { s.opEnds = append(s.opEnds, o) })
}

func (s *fakeStore) note(entry string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, entry)
}

func (s *fakeStore) entries() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.log...)
}

// handlerFor answers calls like a workspace handler, noting each call in the
// store's log so its order relative to the recorder is visible.
func handlerFor(s *fakeStore) *handler {
	return &handler{fn: func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		s.note("call " + name)
		if name == "shell" {
			return `{"status":"exited","exit_code":0,"stdout":"","stderr":"","truncated":false}`, nil
		}
		return mutationOK(ctx, name, args)
	}}
}

func runDurable(t *testing.T, f *fixture, d Durable, obs Observer) Result {
	t.Helper()
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunDurable(ctx, f.config(), "do it", obs, d)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func assertLog(t *testing.T, s *fakeStore, want []string) {
	t.Helper()
	if got := s.entries(); !slices.Equal(got, want) {
		t.Fatalf("log =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if s.cancelledCtx {
		t.Fatal("the recorder received a cancelled context")
	}
}

func assertStoreFailure(t *testing.T, res Result) {
	t.Helper()
	if res.Outcome != OutcomeFailed || res.Failure == nil || res.Failure.Category != FailStore || strings.Contains(res.Failure.Message, "disk full") {
		t.Fatalf("result = %+v failure = %+v, want a safe store failure", res, res.Failure)
	}
}

func isID(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 16
}

func TestDurableRecordsEachStepAroundDispatch(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "read", `{"path":"a.txt"}`),
			callBlock("call-2", "edit", `{"path":"./a.txt","old":"x","new":"y","revision":"r"}`),
			callBlock("call-3", "shell", `{"command":"go test"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	h := handlerFor(s)
	rec := &recorder{}

	res := runDurable(t, f, Durable{RunID: "run-durable", Call: h.call, Recorder: s}, rec.observe)

	if res.Outcome != OutcomeCompleted || res.Text != "Done." || res.RunID != "run-durable" || res.Requests != 2 || res.ToolCalls != 3 {
		t.Fatalf("result = %+v", res)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 read allowed path=",
		"call read",
		"finish-op read allowed ok dispatched=true shell= exit=nil changed=",
		"begin-op call-2 edit allowed path=a.txt",
		"call edit",
		"finish-op edit allowed ok dispatched=true shell= exit=nil changed=a.txt",
		"begin-op call-3 shell allowed path=",
		"call shell",
		"finish-op shell allowed ok dispatched=true shell=exited exit=0 changed=",
		"begin-request 2",
		"finish-request completed reported stop usage=nil",
	})

	// Records correlate with each other and with live progress.
	if s.starts[0].RequestID != res.RequestID || s.reqEnds[0].RequestID != res.RequestID || s.starts[1].RequestID == res.RequestID || s.reqEnds[1].RequestID != s.starts[1].RequestID {
		t.Fatalf("request IDs: starts %+v ends %+v run %s", s.starts, s.reqEnds, res.RequestID)
	}
	if !isID(res.RequestID) || !isID(s.starts[1].RequestID) {
		t.Fatalf("request IDs are not 128-bit: %+v", s.starts)
	}
	events := finishedTools(rec)
	for i, in := range s.intents {
		if in.RequestID != res.RequestID || !isID(in.OperationID) || s.opEnds[i].OperationID != in.OperationID || events[i].OperationID != in.OperationID {
			t.Fatalf("operation %d: intent %+v end %+v event %+v", i, in, s.opEnds[i], events[i])
		}
	}
	if s.intents[0].OperationID == s.intents[1].OperationID {
		t.Fatal("operations share an ID")
	}
	if res.Usage == nil || res.Usage.Input != 10 || !res.UsagePartial {
		t.Fatalf("run usage = %+v partial=%v", res.Usage, res.UsagePartial)
	}
}

func TestDurableRunSendsPriorTurnsFirst(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", callBlock("call-1", "list", `{"path":"."}`)),
		reply("Listed.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	prior := []Turn{
		{Prompt: "first question", Answer: "first answer", Outcome: "completed"},
		{Prompt: "failed question", Answer: "half", Outcome: "failed"},
	}
	res := runDurable(t, f, Durable{RunID: "run-2", Prior: prior, Call: handlerFor(s).call, Recorder: s}, nil)
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v", res)
	}
	want := []sent{
		{soma.RoleUser, "first question"}, {soma.RoleAssistant, "first answer"},
		{soma.RoleUser, "failed question"}, {soma.RoleAssistant, "half" + wantEnding("failed")},
		{soma.RoleUser, "do it"},
	}
	if got := sentMessages(f.bodies[0]); !slices.Equal(got, want) {
		t.Fatalf("messages = %+v, want %+v", got, want)
	}
	if got := sentMessages(f.bodies[1])[:5]; !slices.Equal(got, want) {
		t.Fatalf("follow-up starts with %+v", got)
	}
	if got := toolNames(f, 0); !slices.Equal(got, []string{"list", "read", "find", "grep", "code", "write", "edit", "shell"}) {
		t.Fatalf("agent run offered %v", got)
	}
}

func TestDurableWithoutToolsRecordsOneRequest(t *testing.T) {
	f := newFixture(t, answering("hello"))
	s := newFakeStore()
	prior := []Turn{{Prompt: "q", Answer: "a", Outcome: "completed"}}
	res := runDurable(t, f, Durable{RunID: "run-text", Prior: prior, Recorder: s}, nil)
	if res.Outcome != OutcomeCompleted || res.Text != "hello" || res.RunID != "run-text" {
		t.Fatalf("result = %+v", res)
	}
	assertLog(t, s, []string{"begin-request 1", "finish-request completed reported stop usage=1/1"})
	if s.starts[0].RequestID != res.RequestID {
		t.Fatalf("request ID %q, run request %q", s.starts[0].RequestID, res.RequestID)
	}
	body := f.bodies[0]
	if len(body.Request.Tools) != 0 || len(body.Request.Messages) != 3 {
		t.Fatalf("request = %+v", body.Request)
	}
}

func TestDurableRequestIntentFailureSendsNothing(t *testing.T) {
	for _, agent := range []bool{false, true} {
		t.Run(kindName(agent), func(t *testing.T) {
			f := newFixture(t, func(_ *session) { t.Error("a request was sent without its intent") })
			s := newFakeStore()
			s.failAt = "begin-request 1"
			res := runDurable(t, f, Durable{RunID: "r", Call: agentCall(agent, handlerFor(s).call), Recorder: s}, nil)
			assertStoreFailure(t, res)
			if res.Upstream != UpstreamNotDispatched || res.Requests != 0 {
				t.Fatalf("result = %+v", res)
			}
			if _, posts, _ := f.counts(); posts != 0 {
				t.Fatalf("posts = %d", posts)
			}
			assertLog(t, s, []string{"begin-request 1"})
		})
	}
}

func TestDurableRequestSettlementFailureRunsNoTools(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", callBlock("call-1", "write", `{"path":"a.txt","content":"x"}`))))
	s := newFakeStore()
	s.failAt = "finish-request 1"
	h := handlerFor(s)
	res := runDurable(t, f, Durable{RunID: "r", Call: h.call, Recorder: s}, nil)
	assertStoreFailure(t, res)
	if res.Upstream != UpstreamReported || len(h.invocations()) != 0 {
		t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
	}
	assertLog(t, s, []string{"begin-request 1", "finish-request completed reported tool_calls usage=10/2"})
}

func TestDurableOperationIntentFailureNeverRunsTheHandler(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		callBlock("call-1", "write", `{"path":"a.txt","content":"x"}`),
		callBlock("call-2", "read", `{"path":"a.txt"}`))))
	s := newFakeStore()
	s.failAt = "begin-op 1"
	h := handlerFor(s)
	rec := &recorder{}
	res := runDurable(t, f, Durable{RunID: "r", Call: h.call, Recorder: s}, rec.observe)
	assertStoreFailure(t, res)
	if len(h.invocations()) != 0 || len(toolEvents(rec)) != 0 {
		t.Fatalf("invocations = %v, tool events = %+v", h.invocations(), toolEvents(rec))
	}
	if _, posts, _ := f.counts(); posts != 1 {
		t.Fatalf("posts = %d", posts)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 write allowed path=a.txt",
	})
}

func TestDurableOperationSettlementFailureStopsTheRun(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		callBlock("call-1", "read", `{"path":"a.txt"}`),
		callBlock("call-2", "read", `{"path":"b.txt"}`))))
	s := newFakeStore()
	s.failAt = "finish-op 1"
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	s.hooks["finish-op 1"] = cancel // the store failure wins over a concurrent cancellation
	h := handlerFor(s)
	res, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", Call: h.call, Recorder: s})
	if err != nil {
		t.Fatal(err)
	}
	assertStoreFailure(t, res)
	if n := len(h.invocations()); n != 1 {
		t.Fatalf("invocations = %d, want 1", n)
	}
	if _, posts, _ := f.counts(); posts != 1 {
		t.Fatalf("posts = %d", posts)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 read allowed path=",
		"call read",
		"finish-op read allowed ok dispatched=true shell= exit=nil changed=",
	})
}

func TestDurableRecordsRejectedCallsWithoutDispatch(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "read", `{"path":"../outside.txt"}`),
			callBlock("call-2", "write", `{"path":"/etc/passwd","content":"x"}`),
			callBlock("call-3", "nope", `{"command":"true"}`),
			callBlock("call-4", "list", `{"path":"sub/.."}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	h := handlerFor(s)
	rec := &recorder{}
	res := runDurable(t, f, Durable{RunID: "r", Call: h.call, Recorder: s}, rec.observe)
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 4 {
		t.Fatalf("result = %+v", res)
	}
	if got := h.invocations(); len(got) != 1 || got[0] != (invocation{"list", `{"path":"sub/.."}`}) {
		t.Fatalf("invocations = %v", got)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 read rejected path=",
		"finish-op read rejected rejected dispatched=false shell= exit=nil changed=",
		"begin-op call-2 write rejected path=",
		"finish-op write rejected rejected dispatched=false shell= exit=nil changed=",
		"begin-op call-3 unknown rejected path=",
		"finish-op unknown rejected rejected dispatched=false shell= exit=nil changed=",
		"begin-op call-4 list allowed path=",
		"call list",
		"finish-op list allowed ok dispatched=true shell= exit=nil changed=",
		"begin-request 2",
		"finish-request completed reported stop usage=nil",
	})
	var outcomes []ToolOutcome
	for _, ti := range finishedTools(rec) {
		outcomes = append(outcomes, ti.Outcome)
	}
	if !slices.Equal(outcomes, []ToolOutcome{ToolRejected, ToolRejected, ToolRejected, ToolOK}) {
		t.Fatalf("tool outcomes = %v", outcomes)
	}
	msgs := f.bodies[1].Request.Messages[2:]
	for i := range 2 {
		if !msgs[i].IsError || msgs[i].Text() != wantOutside {
			t.Fatalf("outside-workspace result %d = %+v", i, msgs[i])
		}
	}
}

func TestEphemeralAgentRunsRejectPathsOutsideTheWorkspace(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", callBlock("call-1", "read", `{"path":"a/../../x"}`)),
		reply("Ok.", soma.StopEnd, nil),
	))
	h := &handler{}
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, f.config(), "go", rec.observe, h.call)
	if err != nil || res.Outcome != OutcomeCompleted {
		t.Fatalf("err = %v result = %+v", err, res)
	}
	if len(h.invocations()) != 0 {
		t.Fatalf("invocations = %v", h.invocations())
	}
	if ti := finishedTools(rec); len(ti) != 1 || ti[0].Name != "read" || ti[0].Outcome != ToolRejected {
		t.Fatalf("tool events = %+v", ti)
	}
	if msg := f.bodies[1].Request.Messages[2]; !msg.IsError || msg.Text() != wantOutside {
		t.Fatalf("tool result = %+v", msg)
	}
	if !isID(res.RunID) {
		t.Fatalf("run ID %q is not 128-bit", res.RunID)
	}
}

func TestDurableCancellationWhileHandlerRunsIsRecordedAsDispatched(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		callBlock("call-1", "write", `{"path":"a.txt","content":"x"}`),
		callBlock("call-2", "write", `{"path":"b.txt","content":"x"}`))))
	s := newFakeStore()
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	h := &handler{fn: func(ctx context.Context, name string, _ json.RawMessage) (string, error) {
		s.note("call " + name)
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	}}
	res, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", Call: h.call, Recorder: s})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || len(h.invocations()) != 1 {
		t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
	}
	if _, posts, _ := f.counts(); posts != 1 {
		t.Fatalf("posts = %d", posts)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 write allowed path=a.txt",
		"call write",
		"finish-op write allowed cancelled dispatched=true shell= exit=nil changed=",
	})
}

func TestDurableCancellationAfterIntentDoesNotDispatch(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", callBlock("call-1", "write", `{"path":"a.txt","content":"x"}`))))
	s := newFakeStore()
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	s.hooks["begin-op 1"] = cancel
	h := handlerFor(s)
	res, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", Call: h.call, Recorder: s})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || len(h.invocations()) != 0 {
		t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 write allowed path=a.txt",
		"finish-op write allowed cancelled dispatched=false shell= exit=nil changed=",
	})
}

func TestDurableCancellationAfterRefusedIntentKeepsTheDecision(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		callBlock("call-1", "read", `{"path":"../x"}`),
		callBlock("call-2", "nope", `{"command":"true"}`))))
	s := newFakeStore()
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	s.hooks["begin-op 1"] = cancel
	h := handlerFor(s)
	res, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", Call: h.call, Recorder: s})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || len(h.invocations()) != 0 {
		t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 read rejected path=",
		"finish-op read rejected rejected dispatched=false shell= exit=nil changed=",
	})

	f = newFixture(t, scripted(toolReply("", callBlock("call-1", "nope", `{"command":"true"}`))))
	s = newFakeStore()
	ctx, cancel = deadlineCtx(t, 5*time.Second)
	s.hooks["begin-op 1"] = cancel
	if _, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", Call: h.call, Recorder: s}); err != nil {
		t.Fatal(err)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 unknown rejected path=",
		"finish-op unknown rejected rejected dispatched=false shell= exit=nil changed=",
	})
}

func TestDurableCancellationAfterRequestIntentSendsNothing(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("a request was sent after cancellation") })
	s := newFakeStore()
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	s.hooks["begin-request 1"] = cancel
	res, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", Call: handlerFor(s).call, Recorder: s})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || res.Upstream != UpstreamNotDispatched {
		t.Fatalf("result = %+v", res)
	}
	assertLog(t, s, []string{"begin-request 1", "finish-request cancelled not_dispatched  usage=nil"})
}

func TestDurableContextLimitFailsBeforeAnyIntent(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("over-limit context was sent") })
	s := newFakeStore()
	half := strings.Repeat("a", MaxContextBytes/2)
	prior := []Turn{{Prompt: "q1", Answer: half, Outcome: "completed"}, {Prompt: "q2", Answer: half, Outcome: "completed"}}
	for _, agent := range []bool{false, true} {
		res := runDurable(t, f, Durable{RunID: "r", Prior: prior, Call: agentCall(agent, handlerFor(s).call), Recorder: s}, nil)
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.Upstream != UpstreamNotDispatched {
			t.Fatalf("%s: result = %+v", kindName(agent), res)
		}
	}
	assertLog(t, s, nil)
}

func TestDurableRejectsInvalidInputBeforeStart(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("stream must not be requested") })
	s := newFakeStore()
	call := handlerFor(s).call
	cases := []struct {
		name, field string
		d           Durable
	}{
		{"no recorder", "run", Durable{RunID: "r", Call: call}},
		{"guidance without a handler", "guidance", Durable{RunID: "r", Recorder: s, Guidance: "rules"}},
		{"bad run ID", "run", Durable{RunID: "a b", Recorder: s}},
		{"bad history", "history", Durable{RunID: "r", Prior: []Turn{{Outcome: "completed"}}, Recorder: s}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := deadlineCtx(t, time.Second)
			_, err := RunDurable(ctx, f.config(), "go", nil, tc.d)
			var ie *InputError
			if !errors.As(err, &ie) || ie.Field != tc.field {
				t.Fatalf("err = %v, want an InputError for %q", err, tc.field)
			}
		})
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Fatalf("requests = %d", n)
	}
	assertLog(t, s, nil)
}

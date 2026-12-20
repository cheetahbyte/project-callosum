package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// codeCall is a model call of the code tool with script.
func codeCall(id, script string) soma.Block {
	args, _ := json.Marshal(map[string]string{"script": script})
	return callBlock(id, "code", string(args))
}

// fileHandler answers read with the content of files, as a workspace does.
func fileHandler(files map[string]string) *handler {
	return &handler{fn: func(_ context.Context, name string, args json.RawMessage) (string, error) {
		var a struct{ Path string }
		_ = json.Unmarshal(args, &a)
		content, ok := files[a.Path]
		if name != "read" || !ok {
			return "", fmt.Errorf("%s: no such file", name)
		}
		b, _ := json.Marshal(map[string]any{"path": a.Path, "content": content})
		return string(b), nil
	}}
}

// sentResult returns the tool result for callID in the n-th request.
func sentResult(t *testing.T, f *fixture, n int, callID string) soma.Message {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if n >= len(f.bodies) {
		t.Fatalf("only %d requests were sent", len(f.bodies))
	}
	for _, m := range f.bodies[n].Request.Messages {
		if m.Role == soma.RoleTool && m.CallID == callID {
			return m
		}
	}
	t.Fatalf("request %d holds no result for %s", n, callID)
	return soma.Message{}
}

const filterScript = `
hits = []
for p in ["a.txt", "b.txt"]:
    for l in tools.read(p)["content"].splitlines():
        if l.startswith("keep"):
            hits.append(p + ":" + l)
print(len(hits), hits)
`

func TestCodeSendsTheModelOnlyWhatTheScriptPrints(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", filterScript)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := fileHandler(map[string]string{
		"a.txt": "keep 1\n" + resultSentinel + "\n",
		"b.txt": resultSentinel + "\nkeep 2\n",
	})
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)

	res, err := runAgent(ctx, f.config(), "inspect", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Requests != 2 || res.ToolCalls != 1 || res.NestedCalls != 2 {
		t.Fatalf("result = %+v", res)
	}
	m := sentResult(t, f, 1, "call-1")
	if m.IsError || m.Text() != "2 [\"a.txt:keep 1\", \"b.txt:keep 2\"]\n" {
		t.Fatalf("code result = %+v", m)
	}
	want := []invocation{{"read", `{"path":"a.txt"}`}, {"read", `{"path":"b.txt"}`}}
	if got := h.invocations(); !slices.Equal(got, want) {
		t.Fatalf("invocations = %+v", got)
	}

	// Each nested call is its own operation under the code operation.
	tools := toolEvents(rec)
	var shape []string
	for _, ti := range tools {
		shape = append(shape, fmt.Sprintf("%s %s %s nested=%t", ti.Name, ti.Phase, ti.Outcome, ti.ParentID != ""))
	}
	wantShape := []string{
		"code started  nested=false",
		"read started  nested=true", "read finished ok nested=true",
		"read started  nested=true", "read finished ok nested=true",
		"code finished ok nested=false",
	}
	if !slices.Equal(shape, wantShape) {
		t.Fatalf("tool events =\n%s", strings.Join(shape, "\n"))
	}
	for _, ti := range tools[1:5] {
		if ti.ParentID != tools[0].OperationID || ti.OperationID == tools[0].OperationID || ti.RequestID != tools[0].RequestID {
			t.Fatalf("nested event %+v under %+v", ti, tools[0])
		}
	}
	assertNoLeak(t, rec, res)
}

// Code Mode is always on: every agent run offers code, ephemeral, durable
// or able to delegate, and no option of a run names it.
func TestEveryAgentRunOffersCode(t *testing.T) {
	del := &Delegation{
		CanDelegate: true,
		Delegate:    func(context.Context, DelegateCall) (string, error) { return "", nil },
		Result:      func(context.Context, string) (string, error) { return "", nil },
		Idle:        func(context.Context) error { return nil },
	}
	runs := map[string]func(context.Context, Config) (Result, error){
		"ephemeral": func(ctx context.Context, cfg Config) (Result, error) {
			return RunEphemeral(ctx, cfg, "go", nil, Tools{Call: (&handler{}).call})
		},
		"durable": func(ctx context.Context, cfg Config) (Result, error) {
			return RunDurable(ctx, cfg, "go", nil, Durable{RunID: "r", Call: (&handler{}).call, Recorder: newFakeStore()})
		},
		"delegating": func(ctx context.Context, cfg Config) (Result, error) {
			s := newFakeStore()
			return RunDurable(ctx, cfg, "go", nil, Durable{RunID: "r", Call: (&handler{}).call, Recorder: s, Inbox: closedInbox{}, Delegation: del})
		},
	}
	for name, run := range runs {
		f := newFixture(t, scripted(reply("ok", soma.StopEnd, nil)))
		ctx, _ := deadlineCtx(t, 5*time.Second)
		if res, err := run(ctx, f.config()); err != nil || res.Outcome != OutcomeCompleted {
			t.Fatalf("%s: result = %+v, err = %v", name, res, err)
		}
		var names []string
		for _, s := range f.bodies[0].Request.Tools {
			names = append(names, s.Name)
		}
		if !slices.Contains(names, "code") {
			t.Errorf("%s offers %v", name, names)
		}
	}
}

// closedInbox has nothing pending and closes at once.
type closedInbox struct{}

func (closedInbox) Pending(context.Context) ([]Steer, []Notice, error) { return nil, nil, nil }
func (closedInbox) Close(context.Context, bool) (Closing, error)       { return Closing{Closed: true}, nil }

// A script has exactly the read-only tools, checked like ordinary calls,
// though the run itself may write and run commands.
func TestCodeNestedCallsAreCheckedLikeOrdinaryCalls(t *testing.T) {
	script := `
for r in [
    tools.read("../` + argSentinel + `"),
    tools.read("/etc/passwd"),
    tools.read("a.txt", surprise=True),
    tools.grep("x", path="../up"),
    tools.read("a.txt"),
]:
    print(r.get("error", "ok"))
`
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", script), codeCall("call-2", "tools.read(\"a.txt\")\ntools.write(\"a.txt\", \"x\")")),
		reply("Done.", soma.StopEnd, nil),
	))
	h := fileHandler(map[string]string{"a.txt": "x"})
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)

	res, err := runAgent(ctx, f.config(), "inspect", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 2 || res.NestedCalls != 6 {
		t.Fatalf("result = %+v", res)
	}
	m := sentResult(t, f, 1, "call-1")
	wantLines := []string{
		wantOutside, wantOutside,
		`invalid arguments: only the fields "path", "offset" are allowed`,
		wantOutside,
		"ok", "",
	}
	if got := strings.Split(m.Text(), "\n"); m.IsError || !slices.Equal(got, wantLines) {
		t.Fatalf("code result = %q", m.Text())
	}
	// Only the allowed reads reached the handler; write never did.
	want := []invocation{{"read", `{"path":"a.txt"}`}, {"read", `{"path":"a.txt"}`}}
	if got := h.invocations(); !slices.Equal(got, want) {
		t.Fatalf("invocations = %+v", got)
	}
	var outcomes []ToolOutcome
	for _, ti := range finishedTools(rec) {
		outcomes = append(outcomes, ti.Outcome)
	}
	if !slices.Equal(outcomes, []ToolOutcome{ToolRejected, ToolRejected, ToolRejected, ToolRejected, ToolOK, ToolOK, ToolOK, ToolError}) {
		t.Fatalf("outcomes = %v", outcomes)
	}
	if w := sentResult(t, f, 1, "call-2"); !w.IsError || !strings.Contains(w.Text(), "write") {
		t.Fatalf("write script result = %+v", w)
	}
	assertNoLeak(t, rec, res)
}

func TestCodeFailuresAreErrorsTheModelCanRecoverFrom(t *testing.T) {
	big, _ := json.Marshal(map[string]string{"script": "#" + strings.Repeat("x", maxScriptBytes)})
	f := newFixture(t, scripted(
		toolReply("",
			codeCall("syntax", "tools.read(\"a.txt\")\nprint("),
			codeCall("runtime", "print(\"partial\")\nfail(\"boom\")"),
			codeCall("silent", "x = 1"),
			callBlock("big", "code", string(big))),
		reply("Done.", soma.StopEnd, nil),
	))
	h := fileHandler(nil)
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, f.config(), "inspect", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || len(h.invocations()) != 0 || res.NestedCalls != 0 {
		t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
	}
	if m := sentResult(t, f, 1, "syntax"); !m.IsError || !strings.HasPrefix(m.Text(), "error: ") {
		t.Errorf("syntax = %+v", m)
	}
	if m := sentResult(t, f, 1, "runtime"); !m.IsError || !strings.HasPrefix(m.Text(), "partial\nerror: ") || !strings.Contains(m.Text(), "boom") {
		t.Errorf("runtime = %+v", m)
	}
	if m := sentResult(t, f, 1, "silent"); m.IsError || !strings.Contains(m.Text(), "printed nothing") {
		t.Errorf("silent = %+v", m)
	}
	if m := sentResult(t, f, 1, "big"); !m.IsError || m.Text() != fmt.Sprintf(`invalid arguments: "script" must be at most %d bytes`, maxScriptBytes) {
		t.Errorf("big = %+v", m)
	}
	outcomes := finishedTools(rec)
	if len(outcomes) != 4 || outcomes[0].Outcome != ToolError || outcomes[1].Outcome != ToolError || outcomes[2].Outcome != ToolOK || outcomes[3].Outcome != ToolRejected {
		t.Fatalf("finished = %+v", outcomes)
	}
}

func TestCodeOutputIsCappedAndReportedTruncated(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", "for i in range(2000):\n    print(\"y\" * 99)")),
		reply("Done.", soma.StopEnd, nil),
	))
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	if _, err := runAgent(ctx, f.config(), "inspect", rec.observe, (&handler{}).call); err != nil {
		t.Fatal(err)
	}
	m := sentResult(t, f, 1, "call-1")
	if m.IsError || len(m.Text()) > maxResultBytes || !strings.Contains(m.Text(), "[truncated: the script printed more than") {
		t.Fatalf("len = %d, tail = %q", len(m.Text()), m.Text()[max(0, len(m.Text())-80):])
	}
	if fin := finishedTools(rec); len(fin) != 1 || !fin[0].Truncated {
		t.Fatalf("finished = %+v", fin)
	}
}

func TestStepLimitStopsAScript(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", "while True:\n    pass")),
		reply("Done.", soma.StopEnd, nil),
	))
	ctx, _ := deadlineCtx(t, 30*time.Second)
	res, err := runAgent(ctx, f.config(), "inspect", nil, (&handler{}).call)
	if err != nil {
		t.Fatal(err)
	}
	if m := sentResult(t, f, 1, "call-1"); res.Outcome != OutcomeCompleted || !m.IsError || !strings.Contains(m.Text(), "more steps than allowed") {
		t.Fatalf("result = %+v, code result = %+v", res, m)
	}
}

// Nested calls are charged one by one to a budget shared by every script
// of the run.
func TestNestedCallBudgetIsSharedAcrossTheRun(t *testing.T) {
	loop := "n = 0\nfor i in range(%d):\n    tools.read(\"a.txt\")\n    n += 1\n    print(n)"
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", fmt.Sprintf(loop, maxNestedCalls-1))),
		toolReply("", codeCall("call-2", fmt.Sprintf(loop, 5)), codeCall("call-3", fmt.Sprintf(loop, 5))),
		reply("Done.", soma.StopEnd, nil),
	))
	h := fileHandler(map[string]string{"a.txt": "x"})
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := runAgent(ctx, f.config(), "inspect", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 3 || res.NestedCalls != maxNestedCalls || len(h.invocations()) != maxNestedCalls {
		t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
	}
	limit := fmt.Sprintf("error: this run's limit of %d nested tool calls is spent; the call was not started", maxNestedCalls)
	if m := sentResult(t, f, 2, "call-2"); !m.IsError || m.Text() != "1\n"+limit {
		t.Errorf("call-2 = %q", m.Text())
	}
	if m := sentResult(t, f, 2, "call-3"); !m.IsError || m.Text() != limit {
		t.Errorf("call-3 = %q", m.Text())
	}
}

// The code call is charged to the run's call budget; its nested calls are
// charged only to the nested budget, so a script's batch still fits a run
// with a single call left.
func TestCodeCallCountsAgainstTheRunBudgetAndItsNestedCallsDoNot(t *testing.T) {
	script := "for i in range(3):\n    tools.read(\"a.txt\")\nprint(\"ok\")"
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", script)),
		toolReply("", codeCall("call-2", script)),
	))
	cfg := f.config()
	cfg.Budget = Budget{MaxCalls: 1}
	h := fileHandler(map[string]string{"a.txt": "x"})
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := runAgent(ctx, cfg, "inspect", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.ToolCalls != 1 || res.NestedCalls != 3 || len(h.invocations()) != 3 {
		t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
	}
	if m := sentResult(t, f, 1, "call-1"); m.IsError || m.Text() != "ok\n" {
		t.Fatalf("call-1 = %+v", m)
	}
}

func TestCancelDuringNestedCallStopsTheScriptAndTheRun(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		codeCall("call-1", "tools.read(\"a\")\ntools.read(\"b\")\nprint(\"never\")"),
		callBlock("call-2", "read", `{"path":"c"}`))))
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	rec := &recorder{}
	h := &handler{fn: func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
		cancel()
		<-ctx.Done() // the held call ends only through its context
		return "", ctx.Err()
	}}
	res, err := runAgent(ctx, f.config(), "go", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || res.NestedCalls != 1 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}
	if got := h.invocations(); len(got) != 1 {
		t.Fatalf("invocations after cancellation = %+v", got)
	}
	if _, posts, _ := f.counts(); posts != 1 {
		t.Fatalf("posts = %d; no request may follow cancellation", posts)
	}
	fin := finishedTools(rec)
	if len(fin) != 2 || fin[0].Name != "read" || fin[0].Outcome != ToolCancelled || fin[1].Name != "code" || fin[1].Outcome != ToolCancelled {
		t.Fatalf("finished = %+v", fin)
	}
}

func TestCancelStopsAComputingScript(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", codeCall("call-1", "tools.read(\"a\")\nwhile True:\n    pass"))))
	ctx, cancel := deadlineCtx(t, 30*time.Second)
	h := &handler{fn: func(context.Context, string, json.RawMessage) (string, error) {
		cancel() // the script goes on computing after this call returns
		return "{}", nil
	}}
	res, err := runAgent(ctx, f.config(), "go", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled {
		t.Fatalf("result = %+v", res)
	}
}

func TestDurableCodeRecordsEachNestedCallUnderItsOperation(t *testing.T) {
	script := "print(tools.read(\"a.txt\")[\"content\"][:4])\nprint(tools.read(\"../x\")[\"error\"][:6])"
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", script)),
		reply("Done.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	h := fileHandler(map[string]string{"a.txt": "keep" + resultSentinel})
	inner := h.fn
	h.fn = func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		s.note("call " + name)
		return inner(ctx, name, args)
	}
	rec := &recorder{}
	res := runDurable(t, f, Durable{RunID: "run-code", Call: h.call, Recorder: s}, rec.observe)
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 1 || res.NestedCalls != 2 {
		t.Fatalf("result = %+v", res)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 code allowed path=",
		"begin-op nested 0 read allowed",
		"call read",
		"finish-op read allowed ok dispatched=true shell= exit=nil changed=",
		"begin-op nested 1 read rejected",
		"finish-op read rejected rejected dispatched=false shell= exit=nil changed=",
		"finish-op code allowed ok dispatched=true shell= exit=nil changed=",
		"begin-request 2",
		"finish-request completed reported stop usage=nil",
	})
	parent := s.intents[0]
	ids := map[string]bool{parent.CallID: true}
	for i, in := range s.intents[1:] {
		if in.Parent != parent.OperationID || in.RequestID != parent.RequestID || !isID(in.OperationID) || ids[in.CallID] || in.ArgsSHA256 == "" {
			t.Fatalf("nested intent %d = %+v under %+v", i, in, parent)
		}
		ids[in.CallID] = true
	}
	if parent.Parent != "" {
		t.Fatalf("code intent = %+v", parent)
	}
	// Nested results stay out of what a recorder may retain; the code
	// operation's result is what the model was sent.
	for _, end := range s.opEnds[:2] {
		if end.Parent != parent.OperationID || end.Result != "" {
			t.Fatalf("nested end = %+v", end)
		}
	}
	if end := s.opEnds[2]; end.Parent != "" || end.Result != "keep\nreject\n" || end.Result != sentResult(t, f, 1, "call-1").Text() {
		t.Fatalf("code end = %+v", end)
	}
	assertNoLeak(t, rec, res)
}

func TestDurableNestedIntentFailureNeverRunsTheHandler(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		codeCall("call-1", "tools.read(\"a.txt\")\ntools.read(\"a.txt\")"),
		callBlock("call-2", "read", `{"path":"a.txt"}`))))
	s := newFakeStore()
	s.failAt = "begin-op 2" // the first nested intent
	h := handlerFor(s)
	res := runDurable(t, f, Durable{RunID: "r", Call: h.call, Recorder: s}, nil)
	assertStoreFailure(t, res)
	if len(h.invocations()) != 0 {
		t.Fatalf("invocations = %v", h.invocations())
	}
	if _, posts, _ := f.counts(); posts != 1 {
		t.Fatalf("posts = %d", posts)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 code allowed path=",
		"begin-op nested 0 read allowed",
	})
}

func TestDurableNestedSettlementFailureStopsTheScriptAndTheRun(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		codeCall("call-1", "tools.read(\"a.txt\")\ntools.read(\"a.txt\")"),
		callBlock("call-2", "read", `{"path":"a.txt"}`))))
	s := newFakeStore()
	s.failAt = "finish-op 1" // the first nested settlement
	h := handlerFor(s)
	res := runDurable(t, f, Durable{RunID: "r", Call: h.call, Recorder: s}, nil)
	assertStoreFailure(t, res)
	if n := len(h.invocations()); n != 1 {
		t.Fatalf("invocations = %d, want 1", n)
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op call-1 code allowed path=",
		"begin-op nested 0 read allowed",
		"call read",
		"finish-op read allowed ok dispatched=true shell= exit=nil changed=",
	})
}

// Steering that arrives while a script runs stops it before its next
// nested call; the code call settles and the run goes on to deliver it.
func TestSteeringStopsAScriptBeforeItsNextNestedCall(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", "print(\"one\")\ntools.read(\"a.txt\")\ntools.read(\"a.txt\")\nprint(\"never\")")),
		reply("Done.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	s.steerAt = "begin-op 3" // the second nested intent
	h := handlerFor(s)
	rec := &recorder{}
	res := runDurable(t, f, Durable{RunID: "r", Call: h.call, Recorder: s}, rec.observe)
	if res.Outcome != OutcomeCompleted || len(h.invocations()) != 1 {
		t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
	}
	m := sentResult(t, f, 1, "call-1")
	if !m.IsError || m.Text() != "one\nerror: "+steeredResult {
		t.Fatalf("code result = %q", m.Text())
	}
	if end := s.opEnds[len(s.opEnds)-1]; end.Name != "code" || end.Outcome != ToolError || len(s.opEnds) != 2 {
		t.Fatalf("op ends = %+v", s.opEnds)
	}
	var notStarted int
	for _, e := range rec.all() {
		if e.Kind == EventSteering && e.Steering.Phase == SteeringCallNotStarted && e.Steering.Tool == "read" {
			notStarted++
		}
	}
	if notStarted != 1 {
		t.Fatalf("not-started events = %d", notStarted)
	}
}

func TestOversizeNestedResultReachesTheScriptAsAnError(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", codeCall("call-1", `print(tools.read("big.txt")["error"])`)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := fileHandler(map[string]string{"big.txt": strings.Repeat("x", maxResultBytes)})
	ctx, _ := deadlineCtx(t, 5*time.Second)
	if _, err := runAgent(ctx, f.config(), "inspect", nil, h.call); err != nil {
		t.Fatal(err)
	}
	if m := sentResult(t, f, 1, "call-1"); m.IsError || m.Text() != fmt.Sprintf("the result exceeded %d bytes; ask for less\n", maxResultBytes) {
		t.Fatalf("code result = %q", m.Text())
	}
}

// A script that would need gigabytes ends at its memory limit, as an error
// the model can recover from; the run and its other calls go on.
func TestMemoryLimitStopsAScriptAndTheRunGoesOn(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("",
			codeCall("big", "print(\"before\")\nx = [0] * 1024\nwhile True:\n    x = x + x"),
			callBlock("after", "read", `{"path":"a.txt"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := fileHandler(map[string]string{"a.txt": "x"})
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 30*time.Second)
	res, err := runAgent(ctx, f.config(), "inspect", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 2 {
		t.Fatalf("result = %+v", res)
	}
	if m := sentResult(t, f, 1, "big"); !m.IsError || m.Text() != "before\nerror: the script was stopped: it used more memory than allowed" {
		t.Fatalf("code result = %q", m.Text())
	}
	if m := sentResult(t, f, 1, "after"); m.IsError {
		t.Fatalf("the call after the script = %+v", m)
	}
	if fin := finishedTools(rec); len(fin) != 2 || fin[0].Outcome != ToolError || fin[1].Outcome != ToolOK {
		t.Fatalf("finished = %+v", fin)
	}
}

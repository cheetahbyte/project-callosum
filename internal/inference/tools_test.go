package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

const (
	argSentinel    = "secret-arg-path-7f3a"
	resultSentinel = "secret-result-body-91c2"
	errorSentinel  = "secret-error-text-44d0"
)

func callBlock(id, name, args string) soma.Block {
	return soma.Block{Type: soma.BlockToolCall, CallID: id, Name: name, Args: json.RawMessage(args)}
}

func toolReply(text string, blocks ...soma.Block) soma.Message {
	m := reply(text, soma.StopToolCalls, &soma.Usage{Input: 10, Output: 2})
	m.Blocks = append(m.Blocks, blocks...)
	return m
}

// scripted answers the n-th stream request (0-based) with replies[n].
func scripted(replies ...soma.Message) func(s *session) {
	return func(s *session) {
		s.f.mu.Lock()
		n := s.f.streamPosts - 1
		s.f.mu.Unlock()
		s.start()
		if t := replies[n].Text(); t != "" && replies[n].StopReason == soma.StopToolCalls {
			s.text(t)
		}
		s.done(replies[n], nil)
	}
}

type invocation struct {
	name string
	args string
}

type handler struct {
	mu    sync.Mutex
	calls []invocation
	fn    func(ctx context.Context, name string, args json.RawMessage) (string, error)
}

func (h *handler) call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	h.mu.Lock()
	h.calls = append(h.calls, invocation{name, string(args)})
	h.mu.Unlock()
	if h.fn != nil {
		return h.fn(ctx, name, args)
	}
	return resultSentinel + " for " + name, nil
}

func (h *handler) invocations() []invocation {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]invocation(nil), h.calls...)
}

func toolEvents(rec *recorder) []ToolInfo {
	var out []ToolInfo
	for _, e := range rec.all() {
		if e.Kind == EventTool {
			out = append(out, e.Tool)
		}
	}
	return out
}

func assertNoLeak(t *testing.T, rec *recorder, res Result) {
	t.Helper()
	dump := fmt.Sprintf("%+v %+v", rec.all(), res)
	if res.Usage != nil {
		dump += fmt.Sprintf("%+v", *res.Usage)
	}
	if res.Failure != nil {
		dump += res.Failure.Error()
	}
	for _, s := range []string{argSentinel, resultSentinel, errorSentinel, "call-"} {
		if strings.Contains(dump, s) {
			t.Fatalf("events or result leak %q: %s", s, dump)
		}
	}
}

func TestToolRoundTripFeedsResultsInOrder(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("Looking. ",
			callBlock("call-1", "list", `{"path":"."}`),
			callBlock("call-2", "read", `{"offset":3, "path":"`+argSentinel+`"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	h := &handler{}
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)

	res, err := RunWithTools(ctx, f.config(), "inspect", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Text != "Looking. Done." || res.Requests != 2 || res.ToolCalls != 2 {
		t.Fatalf("result = %+v", res)
	}
	if res.Usage == nil || res.Usage.Input != 10 || !res.UsagePartial {
		t.Fatalf("usage = %+v partial=%v; want reported 10 input, partial", res.Usage, res.UsagePartial)
	}
	want := []invocation{{"list", `{"path":"."}`}, {"read", `{"path":"` + argSentinel + `","offset":3}`}}
	if got := h.invocations(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("invocations = %v, want %v", got, want)
	}

	// Both requests offer the read-only tools, list and read with path required.
	for i, b := range f.bodies {
		tools := b.Request.Tools
		if len(tools) != 4 || tools[0].Name != "list" || tools[1].Name != "read" || tools[2].Name != "find" || tools[3].Name != "grep" {
			t.Fatalf("request %d tools = %+v", i, tools)
		}
		var schema struct {
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tools[1].Schema, &schema); err != nil || fmt.Sprint(schema.Required) != "[path]" || schema.Properties["offset"] == nil {
			t.Fatalf("read schema = %s", tools[1].Schema)
		}
	}
	// The follow-up carries the assistant reply, then paired results in order.
	msgs := f.bodies[1].Request.Messages
	if len(msgs) != 4 || msgs[0].Role != soma.RoleUser || msgs[1].Role != soma.RoleAssistant || len(msgs[1].Blocks) != 3 {
		t.Fatalf("follow-up messages = %+v", msgs)
	}
	for i, id := range []string{"call-1", "call-2"} {
		m := msgs[2+i]
		if m.Role != soma.RoleTool || m.CallID != id || m.IsError || !strings.Contains(m.Text(), resultSentinel) {
			t.Fatalf("result %d = %+v", i, m)
		}
	}

	// Progress: one run, two distinct requests, serial tool operations.
	var reqs []RequestInfo
	for _, e := range rec.all() {
		if e.Kind == EventRequest {
			reqs = append(reqs, e.Request)
		}
	}
	if len(reqs) != 2 || reqs[0].RequestID != res.RequestID || reqs[1].RequestID == reqs[0].RequestID || reqs[1].Number != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
	tools := toolEvents(rec)
	phases := ""
	for _, ti := range tools {
		phases += ti.Name + ":" + string(ti.Phase) + ":" + string(ti.Outcome) + " "
		if ti.RequestID != reqs[0].RequestID || ti.OperationID == "" {
			t.Fatalf("tool event not correlated: %+v", ti)
		}
	}
	if phases != "list:started: list:finished:ok read:started: read:finished:ok " {
		t.Fatalf("tool phases = %q", phases)
	}
	if tools[0].OperationID == tools[2].OperationID {
		t.Fatal("operations share an ID")
	}
	if got := strings.Join(rec.texts(), ""); got != "Looking. " || res.Unstreamed != "Done." {
		t.Fatalf("streamed text = %q, unstreamed = %q", got, res.Unstreamed)
	}
	if !containsState(rec.states(), StateRunningTool) {
		t.Fatalf("states = %v", rec.states())
	}
	assertNoLeak(t, rec, res)
}

func containsState(states []State, s State) bool {
	for _, x := range states {
		if x == s {
			return true
		}
	}
	return false
}

func TestDirectAnswerMakesOneRequestWithoutTools(t *testing.T) {
	f := newFixture(t, scripted(reply("Hi.", soma.StopEnd, &soma.Usage{Output: 1})))
	h := &handler{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunWithTools(ctx, f.config(), "hi", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Text != "Hi." || res.Requests != 1 || res.ToolCalls != 0 || res.UsagePartial {
		t.Fatalf("result = %+v", res)
	}
	if len(h.invocations()) != 0 {
		t.Fatal("tool dispatched for a direct answer")
	}
}

func TestInvalidBatchesDispatchNothing(t *testing.T) {
	ok := `{"path":"."}`
	five := toolReply("", callBlock("call-1", "list", ok), callBlock("call-2", "list", ok), callBlock("call-3", "list", ok), callBlock("call-4", "list", ok), callBlock("call-5", "list", ok))
	cases := []struct {
		name    string
		reply   soma.Message
		outcome Outcome
		cat     FailureCategory
	}{
		{"duplicate call IDs", toolReply("", callBlock("call-1", "list", ok), callBlock("call-1", "read", ok)), OutcomeFailed, FailToolCall},
		{"missing call ID", toolReply("", callBlock("call-1", "list", ok), callBlock("", "read", ok)), OutcomeFailed, FailToolCall},
		{"control character in call ID", toolReply("", callBlock("call\n1", "list", ok)), OutcomeFailed, FailToolCall},
		{"tool stop without calls", toolReply("text only"), OutcomeFailed, FailToolCall},
		{"calls with a normal stop", func() soma.Message {
			m := toolReply("", callBlock("call-1", "list", ok))
			m.StopReason = soma.StopEnd
			return m
		}(), OutcomeFailed, FailToolCall},
		{"truncated reply", func() soma.Message {
			m := toolReply("", callBlock("call-1", "list", ok))
			m.StopReason = soma.StopLength
			return m
		}(), OutcomeIncomplete, ""},
		{"oversized batch", five, OutcomeFailed, FailLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, scripted(tc.reply))
			h := &handler{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := RunWithTools(ctx, f.config(), "go", nil, h.call)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != tc.outcome || (tc.cat != "" && (res.Failure == nil || res.Failure.Category != tc.cat)) {
				t.Fatalf("result = %+v failure=%+v", res, res.Failure)
			}
			if n := len(h.invocations()); n != 0 || res.ToolCalls != 0 {
				t.Fatalf("dispatched %d calls", n)
			}
			if _, posts, _ := f.counts(); posts != 1 {
				t.Fatalf("stream posts = %d, want 1", posts)
			}
		})
	}
}

func TestRejectedAndFailedCallsReturnBoundedErrorsAndModelRecovers(t *testing.T) {
	huge := strings.Repeat("x", 200<<10)
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "shell", `{"path":"."}`),
			callBlock("call-2", "read", `{"path":"a","extra":1}`),
			callBlock("call-3", "read", `{"path":"a","path":"`+argSentinel+`"}`),
			callBlock("call-4", "read", `{"path":"`+argSentinel+`"}`)),
		toolReply("", callBlock("call-5", "list", `{"path":"."}`)),
		reply("Recovered.", soma.StopEnd, nil),
	))
	h := &handler{fn: func(_ context.Context, name string, _ json.RawMessage) (string, error) {
		if name == "read" {
			return "", errors.New(errorSentinel + huge)
		}
		return resultSentinel + huge + "é", nil
	}}
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunWithTools(ctx, f.config(), "go", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Text != "Recovered." || res.ToolCalls != 5 {
		t.Fatalf("result = %+v", res)
	}
	if got := h.invocations(); len(got) != 2 || got[0].name != "read" || got[1].name != "list" {
		t.Fatalf("invocations = %v; only valid calls may dispatch", got)
	}

	msgs := f.bodies[1].Request.Messages[2:]
	if len(msgs) != 4 {
		t.Fatalf("results = %+v", msgs)
	}
	for i, m := range msgs {
		if m.CallID != fmt.Sprintf("call-%d", i+1) || !m.IsError || len(m.Text()) > maxResultBytes {
			t.Fatalf("result %d: id=%s error=%v len=%d", i, m.CallID, m.IsError, len(m.Text()))
		}
	}
	if !strings.HasPrefix(msgs[3].Text(), errorSentinel) || !strings.Contains(msgs[3].Text(), "truncated") {
		t.Fatalf("callback error not passed to the model bounded: %.80q", msgs[3].Text())
	}
	last := f.bodies[2].Request.Messages[7]
	if last.IsError || len(last.Text()) > maxResultBytes || !strings.Contains(last.Text(), "truncated") || !strings.HasPrefix(last.Text(), resultSentinel) {
		t.Fatalf("large result not truncated: len=%d", len(last.Text()))
	}

	var outcomes []string
	for _, ti := range toolEvents(rec) {
		if ti.Phase == ToolFinished {
			outcomes = append(outcomes, ti.Name+":"+string(ti.Outcome)+fmt.Sprint(ti.Truncated))
		}
	}
	if fmt.Sprint(outcomes) != "[unknown:rejectedfalse read:rejectedfalse read:rejectedfalse read:errortrue list:oktrue]" {
		t.Fatalf("outcomes = %v", outcomes)
	}
	assertNoLeak(t, rec, res)
}

func TestInvalidArgumentsAreRejected(t *testing.T) {
	for _, args := range []string{``, `null`, `[]`, `{}`, `{"path":""}`, `{"path":1}`, `{"path":".","offset":-1}`, `{"path":".","offset":1.5}`, `{"path":".","offset":"1"}`, `{"path":"."} {}`} {
		if _, reason := canonicalArgs("read", json.RawMessage(args)); reason == "" {
			t.Errorf("args %q accepted", args)
		}
	}
	got, reason := canonicalArgs("list", json.RawMessage(`{"offset":0,"path":"a/b"}`))
	if reason != "" || string(got) != `{"path":"a/b","offset":0}` {
		t.Fatalf("got %s, %q", got, reason)
	}
}

func TestRequestAndCallLimitsStopBeforeUnusableWork(t *testing.T) {
	t.Run("requests", func(t *testing.T) {
		var replies []soma.Message
		for i := range maxRequests {
			replies = append(replies, toolReply("", callBlock(fmt.Sprintf("call-%d", i), "list", `{"path":"."}`)))
		}
		f := newFixture(t, scripted(replies...))
		h := &handler{}
		ctx, _ := deadlineCtx(t, 5*time.Second)
		res, _ := RunWithTools(ctx, f.config(), "go", nil, h.call)
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.Requests != maxRequests {
			t.Fatalf("result = %+v failure=%+v", res, res.Failure)
		}
		if n := len(h.invocations()); n != maxRequests-1 {
			t.Fatalf("dispatched %d calls; the last batch could not be used", n)
		}
	})
	t.Run("calls", func(t *testing.T) {
		batch := func(r int) soma.Message {
			var b []soma.Block
			for i := range maxCallsPerReply {
				b = append(b, callBlock(fmt.Sprintf("call-%d-%d", r, i), "list", `{"path":"."}`))
			}
			return toolReply("", b...)
		}
		f := newFixture(t, scripted(batch(0), batch(1), batch(2), batch(3), batch(4)))
		h := &handler{}
		ctx, _ := deadlineCtx(t, 5*time.Second)
		res, _ := RunWithTools(ctx, f.config(), "go", nil, h.call)
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.ToolCalls != maxCalls {
			t.Fatalf("result = %+v failure=%+v", res, res.Failure)
		}
		if n := len(h.invocations()); n != maxCalls {
			t.Fatalf("dispatched %d calls, want %d", n, maxCalls)
		}
		if _, posts, _ := f.counts(); posts != 5 {
			t.Fatalf("posts = %d", posts)
		}
	})
}

func TestCancelDuringToolStartsNoFurtherWork(t *testing.T) {
	f := newFixture(t, scripted(toolReply("",
		callBlock("call-1", "read", `{"path":"a"}`),
		callBlock("call-2", "read", `{"path":"b"}`))))
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	rec := &recorder{}
	stopping := make(chan struct{})
	obs := func(e Event) {
		rec.observe(e)
		if e.Kind == EventState && e.State == StateStopping {
			close(stopping)
		}
	}
	h := &handler{fn: func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
		cancel()
		<-stopping // stopping is visible while the tool is still running
		return "", ctx.Err()
	}}
	res, err := RunWithTools(ctx, f.config(), "go", obs, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || res.Upstream != UpstreamReported {
		t.Fatalf("result = %+v", res)
	}
	if n := len(h.invocations()); n != 1 {
		t.Fatalf("dispatched %d calls after cancellation", n)
	}
	if _, posts, _ := f.counts(); posts != 1 {
		t.Fatalf("posts = %d; no request may follow cancellation", posts)
	}
	if !containsState(rec.states(), StateStopping) {
		t.Fatalf("states = %v", rec.states())
	}
	tools := toolEvents(rec)
	if len(tools) != 2 || tools[1].Outcome != ToolCancelled {
		t.Fatalf("tool events = %+v", tools)
	}
}

func TestRunWithToolsRejectsInvalidInputBeforeDispatch(t *testing.T) {
	f := newFixture(t, scripted())
	ctx, _ := deadlineCtx(t, time.Second)
	if _, err := RunWithTools(ctx, f.config(), "go", nil, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	if _, err := RunWithTools(t.Context(), f.config(), "go", nil, (&handler{}).call); err == nil {
		t.Fatal("missing deadline accepted")
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Fatalf("requests = %d", n)
	}
}

func TestEveryToolRunOffersSearchWithinTheWorkspace(t *testing.T) {
	runs := map[string]func(context.Context, Config, string, Observer, func(context.Context, string, json.RawMessage) (string, error)) (Result, error){
		"read-only": RunWithTools, "writes": RunWithWrites, "native": RunNative,
	}
	for mode, run := range runs {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t, scripted(
				toolReply("",
					callBlock("call-1", "find", `{"offset":2,"pattern":"*.go"}`),
					callBlock("call-2", "grep", `{"glob":"*.go","pattern":"func (?i)run","path":"internal"}`),
					callBlock("call-3", "grep", `{"pattern":"x","path":"../outside"}`),
					callBlock("call-4", "find", `{"pattern":"*","path":"/etc"}`)),
				reply("Ok.", soma.StopEnd, nil),
			))
			h := &handler{fn: func(_ context.Context, name string, _ json.RawMessage) (string, error) {
				if name == "grep" {
					return `{"matches":[],"incomplete":"deadline"}`, nil
				}
				return `{"matches":[]}`, nil
			}}
			rec := &recorder{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := run(ctx, f.config(), "search", rec.observe, h.call)
			if err != nil || res.Outcome != OutcomeCompleted {
				t.Fatalf("err = %v result = %+v", err, res)
			}
			offered := map[string]json.RawMessage{}
			for _, ts := range f.bodies[0].Request.Tools {
				offered[ts.Name] = ts.Schema
			}
			for _, name := range []string{"find", "grep"} {
				var schema struct {
					Required []string `json:"required"`
				}
				if err := json.Unmarshal(offered[name], &schema); err != nil || fmt.Sprint(schema.Required) != "[pattern]" {
					t.Fatalf("%s schema = %s", name, offered[name])
				}
			}
			want := []invocation{
				{"find", `{"pattern":"*.go","offset":2}`},
				{"grep", `{"pattern":"func (?i)run","path":"internal","glob":"*.go"}`},
			}
			if got := h.invocations(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("invocations = %v, want %v", got, want)
			}
			var got []string
			for _, ti := range finishedTools(rec) {
				got = append(got, fmt.Sprintf("%s:%s:%t", ti.Name, ti.Outcome, ti.Truncated))
			}
			// An incomplete search is reported as truncated; escapes are denied.
			if fmt.Sprint(got) != "[find:ok:false grep:ok:true grep:denied:false find:denied:false]" {
				t.Fatalf("tool events = %v", got)
			}
		})
	}
}

package inference

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// Fixed texts from the continuation contract, written out independently of
// the implementation.
const (
	wantAborted    = "[Callosum: this reply was aborted before it finished]"
	wantHeader     = "[Callosum record: tool arguments and results of this execution were not retained]"
	wantConfirmed  = "confirmed: this call finished, but its result was not retained"
	wantUnknown    = "unknown: this call started but how it ended was not recorded; it may have taken effect, verify before retrying"
	wantNotStarted = "cancelled: this call never started"
	wantRefused    = "rejected: this call was refused before it ran"
)

func wantEnding(outcome string) string {
	return "[Callosum: this execution ended " + outcome + " without a completed answer; nothing from it will run again]"
}

// msgView is the provider-visible content of one message, without metadata
// such as usage, stop reason or model.
type msgView struct {
	Role     soma.Role
	CallID   string
	ToolName string
	IsError  bool
	Blocks   []blockView
}

type blockView struct {
	Type               soma.BlockType
	Text, CallID, Name string
	Args               string
}

func view(msgs []soma.Message) []msgView {
	out := []msgView{}
	for _, m := range msgs {
		v := msgView{Role: m.Role, CallID: m.CallID, ToolName: m.ToolName, IsError: m.IsError, Blocks: []blockView{}}
		for _, b := range m.Blocks {
			v.Blocks = append(v.Blocks, blockView{Type: b.Type, Text: b.Text, CallID: b.CallID, Name: b.Name, Args: string(b.Args)})
		}
		out = append(out, v)
	}
	return out
}

func userV(text string) msgView {
	return msgView{Role: soma.RoleUser, Blocks: []blockView{{Type: soma.BlockText, Text: text}}}
}

func assistantV(blocks ...blockView) msgView {
	return msgView{Role: soma.RoleAssistant, Blocks: blocks}
}

func textB(text string) blockView { return blockView{Type: soma.BlockText, Text: text} }

func callB(id, name, args string) blockView {
	return blockView{Type: soma.BlockToolCall, CallID: id, Name: name, Args: args}
}

func resultV(id, name, text string, isErr bool) msgView {
	return msgView{Role: soma.RoleTool, CallID: id, ToolName: name, IsError: isErr, Blocks: []blockView{textB(text)}}
}

func assertMessages(t *testing.T, got []soma.Message, want []msgView) {
	t.Helper()
	if g := view(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("messages =\n  %s\nwant\n  %s", dumpViews(g), dumpViews(want))
	}
}

func dumpViews(vs []msgView) string {
	var lines []string
	for _, v := range vs {
		lines = append(lines, fmt.Sprintf("%+v", v))
	}
	return strings.Join(lines, "\n  ")
}

// continueWith runs prompt "next" without tools after prior and returns the
// messages the provider received.
func continueWith(t *testing.T, prior []Turn) []soma.Message {
	t.Helper()
	f := newFixture(t, answering("ok"))
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunDurable(ctx, f.config(), "next", nil, Durable{RunID: "run-next", Prior: prior, Access: AccessNone, Recorder: newFakeStore()})
	if err != nil || res.Outcome != OutcomeCompleted {
		t.Fatalf("err = %v result = %+v", err, res)
	}
	return f.bodies[0].Request.Messages
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestDurableRecordsRepliesPositionsDigestsAndSentResults(t *testing.T) {
	big := strings.Repeat("x", maxResultBytes+100)
	f := newFixture(t, scripted(
		toolReply("Looking.",
			callBlock("call-1", "read", `{"path":"a.txt"}`),
			callBlock("call-2", "nope", `{"x":1}`),
			callBlock("call-3", "read", `{"path":"../x"}`)),
		reply("Done.", soma.StopEnd, nil),
	))
	s := newFakeStore()
	h := &handler{fn: func(context.Context, string, json.RawMessage) (string, error) { return big, nil }}
	res := runDurable(t, f, Durable{RunID: "r", Access: AccessReadOnly, Call: h.call, Recorder: s}, nil)
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v", res)
	}

	wantReplies := []*Reply{
		{Text: "Looking.", Calls: []ReplyCall{
			{Position: 0, CallID: "call-1", Tool: "read", Name: "read", Arguments: json.RawMessage(`{"path":"a.txt"}`)},
			{Position: 1, CallID: "call-2", Tool: "unknown", Name: "nope", Arguments: json.RawMessage(`{"x":1}`)},
			{Position: 2, CallID: "call-3", Tool: "read", Name: "read", Arguments: json.RawMessage(`{"path":"../x"}`)},
		}},
		{Text: "Done."},
	}
	for i, end := range s.reqEnds {
		if !reflect.DeepEqual(end.Reply, wantReplies[i]) {
			t.Fatalf("reply %d = %+v, want %+v", i, end.Reply, wantReplies[i])
		}
	}

	wantArgs := []string{`{"path":"a.txt"}`, `{"x":1}`, `{"path":"../x"}`}
	for i, in := range s.intents {
		if in.Position != i || in.ArgsSHA256 != digest(wantArgs[i]) {
			t.Fatalf("intent %d = %+v", i, in)
		}
	}

	// Each recorded result is exactly what the model was sent, after capping.
	sentResults := f.bodies[1].Request.Messages[2:]
	if len(s.opEnds) != 3 || len(sentResults) != 3 {
		t.Fatalf("op ends = %d, sent results = %d", len(s.opEnds), len(sentResults))
	}
	for i, end := range s.opEnds {
		if end.Result != sentResults[i].Text() || end.IsError != sentResults[i].IsError {
			t.Fatalf("op %d recorded (%.40q, %v), sent (%.40q, %v)", i, end.Result, end.IsError, sentResults[i].Text(), sentResults[i].IsError)
		}
	}
	if r := s.opEnds[0]; len(r.Result) != maxResultBytes || !strings.HasSuffix(r.Result, "bytes]") || r.IsError {
		t.Fatalf("capped result: %d bytes, error %v", len(r.Result), r.IsError)
	}
	if r := s.opEnds[1]; r.Result != "unknown tool; the available tools are list, read, find and grep" || !r.IsError {
		t.Fatalf("rejected result = %+v", r)
	}
	if r := s.opEnds[2]; r.Result != "denied: the path is outside the workspace this run may access" || !r.IsError {
		t.Fatalf("denied result = %+v", r)
	}
}

func TestDurableRecordsNoReplyWhenNoneArrived(t *testing.T) {
	f := newFixture(t, func(s *session) {
		writeSomaError(s.w, 401, wire.Error{Kind: "auth", Message: "no"})
	})
	s := newFakeStore()
	runDurable(t, f, Durable{RunID: "r", Access: AccessReadOnly, Call: handlerFor(s).call, Recorder: s}, nil)
	if len(s.reqEnds) != 1 || s.reqEnds[0].Reply != nil {
		t.Fatalf("request ends = %+v, want one without a reply", s.reqEnds)
	}
}

// abortingWithCall streams text, waits for the abort, then settles an
// aborted reply that holds the text and an incomplete write call.
func abortingWithCall(s *session) {
	s.start()
	s.text("par")
	s.awaitAbort()
	m := reply("partial", soma.StopAborted, nil)
	m.Blocks = append(m.Blocks, callBlock("call-1", "write", `{"path":"a.txt"}`))
	s.done(m, &wire.Error{Kind: "other", Message: "context canceled"})
}

func TestAbortedReplyIsRecordedWithoutCallsAndNothingRuns(t *testing.T) {
	for _, access := range []Access{AccessNone, AccessWrite} {
		t.Run(string(access), func(t *testing.T) {
			f := newFixture(t, abortingWithCall)
			s := newFakeStore()
			h := handlerFor(s)
			ctx, cancel := deadlineCtx(t, 10*time.Second)
			rec := &recorder{onText: func(string) { cancel() }}
			res, err := RunDurable(ctx, f.config(), "do it", rec.observe, Durable{RunID: "r", Access: access, Call: h.call, Recorder: s})
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeCancelled || len(h.invocations()) != 0 || len(s.intents) != 0 {
				t.Fatalf("result = %+v, invocations = %v, intents = %+v", res, h.invocations(), s.intents)
			}
			if _, posts, _ := f.counts(); posts != 1 {
				t.Fatalf("posts = %d", posts)
			}
			if got := s.reqEnds[0].Reply; !reflect.DeepEqual(got, &Reply{Text: "partial", Aborted: true}) {
				t.Fatalf("reply = %+v", got)
			}
		})
	}
}

func TestAbortedReplyKeepsItsTextMarkedAndNeverSendsItsCalls(t *testing.T) {
	call := PriorCall{CallID: "call-1", Name: "write", Tool: "write", Arguments: json.RawMessage(`{"path":"a.txt"}`), State: CallNotStarted}
	prior := []Turn{
		{Prompt: "first", Answer: "par", Outcome: "cancelled", Retained: true,
			Replies: []PriorReply{{Text: "partial", Aborted: true, Calls: []PriorCall{call}}}},
		{Prompt: "second", Outcome: "stopped", Retained: true,
			Replies: []PriorReply{{Aborted: true, Calls: []PriorCall{call}}}},
	}
	assertMessages(t, continueWith(t, prior), []msgView{
		userV("first"),
		assistantV(textB("partial"), textB(wantAborted), textB(wantEnding("cancelled"))),
		userV("second"),
		assistantV(textB(wantEnding("stopped"))),
		userV("next"),
	})
}

func TestRetainedCleanContinueMatchesNoRestartBaseline(t *testing.T) {
	final := reply("Edited.", soma.StopEnd, nil)
	f := newFixture(t, scripted(
		toolReply("Reading first.",
			callBlock("call-1", "read", `{"path":"a.txt"}`),
			callBlock("call-2", "edit", `{"path":"a.txt","old":"x","new":"y","revision":"r1"}`)),
		final,
	))
	s := newFakeStore()
	first := runDurable(t, f, Durable{RunID: "run-1", Access: AccessWrite, Call: handlerFor(s).call, Recorder: s}, nil)
	if first.Outcome != OutcomeCompleted {
		t.Fatalf("first run = %+v", first)
	}
	// The baseline is the context an in-process follow-up would send: the
	// last request of the first run, its final reply and the new prompt.
	final.Role = soma.RoleAssistant // as the session sends it
	baseline := append(append([]soma.Message(nil), f.bodies[1].Request.Messages...), final, userMessage("next"))

	// Rebuild the turn only from what the recorder received.
	turn := Turn{Prompt: "do it", Answer: first.Text, Outcome: string(first.Outcome), Retained: true}
	op := 0
	for _, end := range s.reqEnds {
		pr := PriorReply{Text: end.Reply.Text, Aborted: end.Reply.Aborted}
		for _, c := range end.Reply.Calls {
			in, settled := s.intents[op], s.opEnds[op]
			op++
			if in.RequestID != end.RequestID || in.CallID != c.CallID || in.Position != c.Position {
				t.Fatalf("intent %+v does not pair with call %+v", in, c)
			}
			pr.Calls = append(pr.Calls, PriorCall{CallID: c.CallID, Name: c.Name, Tool: c.Tool, Arguments: c.Arguments,
				State: CallConfirmed, Result: &PriorResult{Content: settled.Result, IsError: settled.IsError}})
		}
		turn.Replies = append(turn.Replies, pr)
	}

	got := continueWith(t, []Turn{turn})
	if !reflect.DeepEqual(view(got), view(baseline)) {
		t.Fatalf("continued context =\n  %s\nbaseline\n  %s", dumpViews(view(got)), dumpViews(view(baseline)))
	}
	if len(got) != 6 {
		t.Fatalf("context has %d messages, want prompt, reply, two results, answer and prompt", len(got))
	}
}

func TestRetainedStoppedBatchPairsEveryCallInOrder(t *testing.T) {
	prior := []Turn{{Prompt: "fix it", Answer: "", Outcome: "stopped", Retained: true, Replies: []PriorReply{{
		Calls: []PriorCall{
			{CallID: "c1", Name: "read", Tool: "read", Arguments: json.RawMessage(`{"path":"a"}`), State: CallConfirmed, Result: &PriorResult{Content: "alpha"}},
			{CallID: "c2", Name: "shell", Tool: "shell", Arguments: json.RawMessage(`{"command":"go test"}`), State: CallUnknown},
			{CallID: "c3", Name: "edit", Tool: "edit", Arguments: json.RawMessage(`{"path":"a"}`), State: CallNotStarted},
		},
	}}}}
	assertMessages(t, continueWith(t, prior), []msgView{
		userV("fix it"),
		assistantV(callB("c1", "read", `{"path":"a"}`), callB("c2", "shell", `{"command":"go test"}`), callB("c3", "edit", `{"path":"a"}`)),
		resultV("c1", "read", "alpha", false),
		resultV("c2", "shell", wantUnknown, true),
		resultV("c3", "edit", wantNotStarted, true),
		assistantV(textB(wantEnding("stopped"))),
		userV("next"),
	})
}

func TestRetainedRefusedAndUnretainedResultsUseFixedMarkers(t *testing.T) {
	prior := []Turn{{Prompt: "go", Answer: "Done.", Outcome: "completed", Retained: true, Replies: []PriorReply{
		{Text: "Trying.", Calls: []PriorCall{
			{CallID: "c1", Name: "read", Tool: "read", Arguments: json.RawMessage(`{"path":"../x"}`), State: CallRefused, Result: &PriorResult{Content: "denied: outside", IsError: true}},
			{CallID: "c2", Name: "nope", Tool: "unknown", Arguments: json.RawMessage(`{}`), State: CallRefused},
			{CallID: "c3", Name: "list", Tool: "list", Arguments: json.RawMessage(`{"path":"."}`), State: CallConfirmed},
		}},
		{Text: "Done."},
	}}}
	assertMessages(t, continueWith(t, prior), []msgView{
		userV("go"),
		assistantV(textB("Trying."), callB("c1", "read", `{"path":"../x"}`), callB("c2", "nope", `{}`), callB("c3", "list", `{"path":"."}`)),
		resultV("c1", "read", "denied: outside", true),
		resultV("c2", "nope", wantRefused, true),
		resultV("c3", "list", wantConfirmed, false),
		assistantV(textB("Done.")),
		userV("next"),
	})
}

func TestSummaryModeSendsARecordWithoutCallsArgumentsOrResults(t *testing.T) {
	prior := []Turn{{Prompt: "change it", Answer: "Half done.", Outcome: "interrupted", Replies: []PriorReply{
		{Calls: []PriorCall{
			{CallID: "c1", Name: "edit", Tool: "edit", Arguments: json.RawMessage(`{"path":"` + argSentinel + `"}`), State: CallConfirmed,
				Result: &PriorResult{Content: resultSentinel}, Detail: `changed "a.txt"`},
			{CallID: "c2", Name: "shell", Tool: "shell", State: CallUnknown, Detail: "workspace effects untracked"},
		}},
		{Calls: []PriorCall{{CallID: "c3", Name: "read", Tool: "read", State: CallNotStarted}}},
	}}}
	got := continueWith(t, prior)
	assertMessages(t, got, []msgView{
		userV("change it"),
		assistantV(
			textB(wantHeader+"\n"+
				`- tool=edit state=confirmed changed "a.txt"`+"\n"+
				"- tool=shell state=unknown workspace effects untracked: this call started but how it ended was not recorded; it may have taken effect, verify before retrying\n"+
				"- tool=read state=not_started\n"+
				"\nHalf done."),
			textB(wantEnding("interrupted"))),
		userV("next"),
	})
	dump, _ := json.Marshal(got)
	for _, leak := range []string{argSentinel, resultSentinel, "c1", "c2"} {
		if strings.Contains(string(dump), leak) {
			t.Fatalf("summary leaks %q: %s", leak, dump)
		}
	}
}

func TestSummaryModeWithoutCallsSendsTheAnswer(t *testing.T) {
	prior := []Turn{
		{Prompt: "q1", Answer: "a1", Outcome: "completed", Replies: []PriorReply{{}}},
		{Prompt: "q2", Answer: "", Outcome: "unfinished"},
	}
	assertMessages(t, continueWith(t, prior), []msgView{
		userV("q1"), assistantV(textB("a1")),
		userV("q2"), assistantV(textB(wantEnding("unfinished"))),
		userV("next"),
	})
}

func TestMalformedHistoryIsRejectedBeforeAnyRequest(t *testing.T) {
	retained := func(c PriorCall) []Turn {
		return []Turn{{Prompt: "q", Answer: "a", Outcome: "completed", Retained: true, Replies: []PriorReply{{Calls: []PriorCall{c}}}}}
	}
	ok := PriorCall{CallID: "c1", Name: "read", Arguments: json.RawMessage(`{}`), State: CallConfirmed}
	badState, noID, noName, badArgs := ok, ok, ok, ok
	badState.State = "maybe"
	noID.CallID = ""
	noName.Name = ""
	badArgs.Arguments = json.RawMessage(`{`)
	dup := []Turn{{Prompt: "q", Answer: "a", Outcome: "completed", Retained: true, Replies: []PriorReply{{Calls: []PriorCall{ok, ok}}}}}
	cases := map[string][]Turn{
		"unknown outcome":       {{Prompt: "q", Answer: "a", Outcome: ""}},
		"turn without prompt":   {{Prompt: " ", Outcome: "failed"}},
		"unknown call state":    retained(badState),
		"call without ID":       retained(noID),
		"call without name":     retained(noName),
		"malformed arguments":   retained(badArgs),
		"duplicate call IDs":    dup,
		"summary unknown state": {{Prompt: "q", Answer: "a", Outcome: "completed", Replies: []PriorReply{{Calls: []PriorCall{badState}}}}},
	}
	for name, prior := range cases {
		t.Run(name, func(t *testing.T) {
			var ie *InputError
			if err := CheckContext(0, prior, "next"); !errors.As(err, &ie) || ie.Field != "history" {
				t.Fatalf("CheckContext err = %v, want a history input error", err)
			}
			f := newFixture(t, func(_ *session) { t.Error("malformed history was sent") })
			s := newFakeStore()
			ctx, _ := deadlineCtx(t, time.Second)
			if _, err := RunDurable(ctx, f.config(), "next", nil, Durable{RunID: "r", Prior: prior, Access: AccessNone, Recorder: s}); !errors.As(err, &ie) || ie.Field != "history" {
				t.Fatalf("RunDurable err = %v", err)
			}
			assertLog(t, s, nil)
		})
	}
}

func TestCheckContextCountsEverythingSentAgainstTheLimit(t *testing.T) {
	prior := []Turn{{Prompt: "q", Outcome: "failed", Retained: true, Replies: []PriorReply{{Text: "t", Calls: []PriorCall{
		{CallID: "c1", Name: "read", Arguments: json.RawMessage(`{"a":1}`), State: CallUnknown},
	}}}}}
	// prompt + reply text + arguments + unknown marker + ending note + new prompt
	size := len("q") + len("t") + len(`{"a":1}`) + len(wantUnknown) + len(wantEnding("failed")) + len("next")
	if err := CheckContext(size, prior, "next"); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	var le *LimitError
	if err := CheckContext(size-1, prior, "next"); !errors.As(err, &le) || le.Size != size || le.Limit != size-1 {
		t.Fatalf("over the limit: err = %v", err)
	}
	if err := CheckContext(0, prior, "next"); err != nil {
		t.Fatalf("default limit: %v", err)
	}
	for _, bad := range []int{-1, MaxContextBytes + 1} {
		var ie *InputError
		if err := CheckContext(bad, prior, "next"); !errors.As(err, &ie) || ie.Field != "context" {
			t.Fatalf("limit %d: err = %v", bad, err)
		}
	}
}

func TestDurableConfiguredContextLimitSendsNothing(t *testing.T) {
	prior := []Turn{{Prompt: "q", Answer: strings.Repeat("a", 100), Outcome: "completed"}}
	for _, access := range []Access{AccessNone, AccessWrite} {
		t.Run(string(access), func(t *testing.T) {
			f := newFixture(t, func(_ *session) { t.Error("over-limit context was sent") })
			s := newFakeStore()
			res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: 100, Access: access, Call: handlerFor(s).call, Recorder: s}, nil)
			if res.Outcome != OutcomeFailed || res.Failure == nil || res.Failure.Category != FailLimit || res.Upstream != UpstreamNotDispatched || res.Requests != 0 {
				t.Fatalf("result = %+v", res)
			}
			if !strings.Contains(res.Failure.Message, "context limit of 100 bytes") {
				t.Fatalf("message = %q", res.Failure.Message)
			}
			if n, _, _ := f.counts(); n != 0 {
				t.Fatalf("server saw %d requests", n)
			}
			assertLog(t, s, nil)
		})
	}
	for _, bad := range []int{-1, MaxContextBytes + 1} {
		f := newFixture(t, func(_ *session) { t.Error("stream must not be requested") })
		ctx, _ := deadlineCtx(t, time.Second)
		var ie *InputError
		if _, err := RunDurable(ctx, f.config(), "go", nil, Durable{RunID: "r", MaxContextBytes: bad, Access: AccessNone, Recorder: newFakeStore()}); !errors.As(err, &ie) || ie.Field != "context" {
			t.Fatalf("limit %d: err = %v", bad, err)
		}
	}
}

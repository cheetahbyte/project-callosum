package inference

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func answering(text string) func(s *session) {
	return func(s *session) {
		s.start()
		s.text(text)
		s.done(reply(text, soma.StopEnd, &soma.Usage{Input: 1, Output: 1}), nil)
	}
}

type sent struct {
	role soma.Role
	text string
}

func sentMessages(body wire.StreamRequest) []sent {
	var out []sent
	for _, m := range body.Request.Messages {
		out = append(out, sent{m.Role, m.Text()})
	}
	return out
}

func TestConversationSendsEveryTurnWithEndingNotesThenPrompt(t *testing.T) {
	f := newFixture(t, answering("third answer"))
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 10*time.Second)
	prior := []Turn{
		{Prompt: "first question", Answer: "first answer", Outcome: "completed"},
		{Prompt: "failed question", Answer: "half an ans", Outcome: "failed"},
		{Prompt: "cancelled question", Answer: "", Outcome: "cancelled"},
		{Prompt: "cut question", Answer: "cut ans", Outcome: "incomplete"},
		{Prompt: "second question", Answer: "second answer", Outcome: "completed"},
	}

	res, err := RunConversation(ctx, f.config(), "run-from-store", prior, "third question", rec.observe)
	if err != nil {
		t.Fatal(err)
	}

	if res.Outcome != OutcomeCompleted || res.Text != "third answer" {
		t.Fatalf("result = %+v", res)
	}
	if got := rec.texts(); !slices.Equal(got, []string{"third answer"}) {
		t.Errorf("texts = %q, want only the new answer", got)
	}
	if res.RunID != "run-from-store" || res.RequestID == "" || res.RequestID == res.RunID || res.Initiator != InitiatorUser {
		t.Errorf("run info = %+v", res.RunInfo)
	}
	if events := rec.all(); events[0].Kind != EventStarted || events[0].Run != res.RunInfo {
		t.Errorf("first event = %+v, want started with %+v", events[0], res.RunInfo)
	}
	if _, posts, dispatches := f.counts(); posts != 1 || dispatches != 1 {
		t.Fatalf("stream posts = %d dispatches = %d, want 1", posts, dispatches)
	}
	body := f.bodies[0]
	// Completed text-only turns stay exactly prompt and answer; any other
	// turn keeps its partial answer and ends with a fixed note.
	assertMessages(t, body.Request.Messages, []msgView{
		userV("first question"),
		assistantV(textB("first answer")),
		userV("failed question"),
		assistantV(textB("half an ans"), textB(wantEnding("failed"))),
		userV("cancelled question"),
		assistantV(textB(wantEnding("cancelled"))),
		userV("cut question"),
		assistantV(textB("cut ans"), textB(wantEnding("incomplete"))),
		userV("second question"),
		assistantV(textB("second answer")),
		userV("third question"),
	})
	for _, m := range body.Request.Messages {
		for _, b := range m.Blocks {
			if b.Type != soma.BlockText {
				t.Errorf("non-text block %+v sent", b)
			}
		}
		if m.CallID != "" || m.ToolName != "" || m.IsError {
			t.Errorf("tool fields sent: %+v", m)
		}
	}
	if len(body.Request.Tools) != 0 || body.Upstream != "scripted" || body.Request.Model != "test-model" {
		t.Errorf("request = %+v", body)
	}
}

func TestConversationWithoutPriorSendsOnlyPrompt(t *testing.T) {
	f := newFixture(t, answering("hi"))
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := RunConversation(ctx, f.config(), "r1", nil, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.RunID != "r1" {
		t.Fatalf("result = %+v", res)
	}
	if got := sentMessages(f.bodies[0]); !slices.Equal(got, []sent{{soma.RoleUser, "hello"}}) {
		t.Errorf("messages = %+v", got)
	}
}

func TestConversationOverContextLimitFailsBeforeDispatch(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("over-limit context was sent") })
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 10*time.Second)
	half := strings.Repeat("a", MaxContextBytes/2)
	prior := []Turn{
		{Prompt: "q1", Answer: half, Outcome: "completed"},
		{Prompt: "q2", Answer: half, Outcome: "completed"},
	}

	res, err := RunConversation(ctx, f.config(), "run-big", prior, "one more", rec.observe)
	if err != nil {
		t.Fatalf("err = %v, want a started run with a limit failure", err)
	}
	if res.Outcome != OutcomeFailed || res.Failure == nil || res.Failure.Category != FailLimit || res.Upstream != UpstreamNotDispatched {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if res.RunID != "run-big" || res.Text != "" || res.Partial || res.Usage != nil {
		t.Errorf("result = %+v", res)
	}
	if !strings.Contains(res.Failure.Message, "context") {
		t.Errorf("message %q does not name the limit", res.Failure.Message)
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
	if states := rec.states(); len(states) != 0 {
		t.Errorf("states = %v, want none before a request", states)
	}
}

func TestConversationUnfinishedTurnsCountTowardLimit(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("over-limit context was sent") })
	ctx, _ := deadlineCtx(t, 10*time.Second)
	huge := strings.Repeat("b", MaxContextBytes)
	prior := []Turn{{Prompt: "q", Answer: huge, Outcome: "failed"}}
	res, err := RunConversation(ctx, f.config(), "r", prior, "next", nil)
	if err != nil || res.Outcome != OutcomeFailed || res.Failure == nil || res.Failure.Category != FailLimit {
		t.Fatalf("err = %v result = %+v", err, res)
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
}

func TestConversationRejectsInvalidInputBeforeStart(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("stream must not be requested") })
	ctx, _ := deadlineCtx(t, 10*time.Second)
	ok := []Turn{{Prompt: "q", Answer: "a", Outcome: "completed"}}
	cases := []struct {
		name, field, runID, prompt string
		prior                      []Turn
		ctx                        context.Context
	}{
		{"blank prompt", "prompt", "r", " ", ok, ctx},
		{"prompt over limit", "prompt", "r", strings.Repeat("p", MaxContextBytes+1), nil, ctx},
		{"no deadline", "deadline", "r", "p", ok, t.Context()},
		{"no run id", "run", "", "p", ok, ctx},
		{"run id with space", "run", "a b", "p", ok, ctx},
		{"run id with control", "run", "a\nb", "p", ok, ctx},
		{"run id too long", "run", strings.Repeat("r", 129), "p", ok, ctx},
		{"completed turn without answer", "history", "r", "p", []Turn{{Prompt: "q", Answer: " ", Outcome: "completed"}}, ctx},
		{"completed turn without prompt", "history", "r", "p", []Turn{{Prompt: "", Answer: "a", Outcome: "completed"}}, ctx},
		{"turn with unknown outcome", "history", "r", "p", []Turn{{Prompt: "q", Answer: "a", Outcome: ""}}, ctx},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := RunConversation(tc.ctx, f.config(), tc.runID, tc.prior, tc.prompt, func(Event) { called = true })
			var ie *InputError
			if !errors.As(err, &ie) || ie.Field != tc.field {
				t.Fatalf("err = %v, want input error for %s", err, tc.field)
			}
			if called {
				t.Error("observer called for a rejected request")
			}
		})
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
}

func TestConversationCancelBeforeDispatchSendsNothing(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("stream requested after cancellation") })
	ctx, cancel := deadlineCtx(t, 10*time.Second)
	cancel()
	res, err := RunConversation(ctx, f.config(), "r", []Turn{{Prompt: "q", Answer: "a", Outcome: "completed"}}, "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || res.Upstream != UpstreamNotDispatched || res.RunID != "r" {
		t.Fatalf("result = %+v", res)
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
}

func TestValidateChecksInputWithoutContactingSoma(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("stream must not be requested") })
	ctx, _ := deadlineCtx(t, 10*time.Second)
	if err := Validate(ctx, f.config(), "fine"); err != nil {
		t.Errorf("valid input: %v", err)
	}
	bad := f.config()
	bad.Token = "$SOMA_TOKEN"
	cases := []struct {
		name, field, prompt string
		cfg                 Config
		ctx                 context.Context
	}{
		{"blank prompt", "prompt", "\n", f.config(), ctx},
		{"prompt over limit", "prompt", strings.Repeat("p", MaxContextBytes+1), f.config(), ctx},
		{"no deadline", "deadline", "p", f.config(), t.Context()},
		{"env token", "token", "p", bad, ctx},
	}
	for _, tc := range cases {
		var ie *InputError
		if err := Validate(tc.ctx, tc.cfg, tc.prompt); !errors.As(err, &ie) || ie.Field != tc.field {
			t.Errorf("%s: err = %v, want input error for %s", tc.name, err, tc.field)
		}
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
}

func TestRunKeepsNoConversationLimit(t *testing.T) {
	f := newFixture(t, answering("ok"))
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := Run(ctx, f.config(), strings.Repeat("p", MaxContextBytes+1), nil)
	if err != nil || res.Outcome != OutcomeCompleted {
		t.Fatalf("err = %v result = %+v, want the M1 run unchanged", err, res)
	}
}

package inference

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

func assertSendable(t *testing.T, msgs []soma.Message) {
	t.Helper()
	for i, m := range msgs {
		if len(m.Blocks) == 0 {
			t.Errorf("message %d (%s) has no content", i, m.Role)
		}
		for _, b := range m.Blocks {
			if b.Type == soma.BlockText && strings.TrimSpace(b.Text) == "" {
				t.Errorf("message %d (%s) has a blank text block", i, m.Role)
			}
		}
	}
}

func TestEmptyReplyIsRetriedOnceWithoutRepeatingTools(t *testing.T) {
	empty := func(text string) soma.Message { return reply(text, soma.StopEnd, &soma.Usage{Input: 3, Output: 1}) }
	call := toolReply("", callBlock("call-1", "list", `{"path":"."}`))
	for _, tc := range []struct {
		name     string
		agent    bool
		replies  []soma.Message
		maxReqs  int
		wantText string
		requests int
	}{
		{"text run recovers", false, []soma.Message{empty(""), reply("Hi.", soma.StopEnd, nil)}, 0, "Hi.", 2},
		{"text run stays empty", false, []soma.Message{empty(""), empty("")}, 0, "", 2},
		{"agent recovers after a tool", true, []soma.Message{call, empty(" \n"), reply("Done.", soma.StopEnd, nil)}, 0, "Done.", 3},
		{"agent stays empty after a tool", true, []soma.Message{call, empty(""), empty("")}, 0, "", 3},
		{"no request left for a retry", true, []soma.Message{call, empty("")}, 2, "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, scripted(tc.replies...))
			h, s := &handler{}, newFakeStore()
			cfg := f.config()
			cfg.Budget.MaxRequests = tc.maxReqs
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := RunDurable(ctx, cfg, "do it", nil, Durable{RunID: "r", Recorder: s, Call: agentCall(tc.agent, h.call)})
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeCompleted || res.Text != tc.wantText || res.FinalReply != tc.wantText || res.Requests != tc.requests {
				t.Fatalf("result = %+v failure = %+v", res, res.Failure)
			}
			if posts(f) != tc.requests || len(s.starts) != tc.requests || len(s.reqEnds) != tc.requests {
				t.Fatalf("posts = %d, recorded %d starts and %d ends, want %d", posts(f), len(s.starts), len(s.reqEnds), tc.requests)
			}
			if n := len(h.invocations()); tc.agent && n != 1 {
				t.Errorf("tool ran %d times, want 1", n)
			}
			for i := range tc.requests {
				assertSendable(t, requestMessages(f, i))
			}
		})
	}
}

func TestEmptyReplyAfterAYieldToAChildDoesNotEndTheRun(t *testing.T) {
	tr := newFakeTree()
	f := newFixture(t, scripted(
		toolReply("", callBlock("call-1", "delegate", `{"brief":"look","role":"worker"}`)),
		reply("", soma.StopEnd, nil),
		reply("", soma.StopEnd, nil),
		reply("", soma.StopEnd, nil),
		reply("Found it.", soma.StopEnd, nil),
	))
	ctx, _ := deadlineCtx(t, 10*time.Second)
	done := startDurable(ctx, t, f, tr.durable(true), nil)
	awaitIdle(t, tr)
	tr.settle(Notice{ChildRunID: "child-1", CallID: "call-1", Outcome: "completed", Summary: "evidence"})
	tr.wake <- struct{}{}
	res := awaitResult(t, done)
	if res.Outcome != OutcomeCompleted || res.Text != "Found it." || posts(f) != 5 {
		t.Fatalf("result = %+v after %d requests", res, posts(f))
	}
	for i := range 5 {
		assertSendable(t, requestMessages(f, i))
	}
}

func TestContinuationAcceptsACompletedTurnWithoutAnAnswer(t *testing.T) {
	calls := []PriorReply{{Calls: []PriorCall{{CallID: "c1", Name: "list", Tool: "list", Arguments: []byte(`{"path":"."}`), State: CallConfirmed, Result: &PriorResult{Content: "a.txt"}}}}, {Text: " "}}
	for name, prior := range map[string]Turn{
		"no reply":         {Prompt: "first", Outcome: "completed"},
		"blank answer":     {Prompt: "first", Answer: " ", Outcome: "completed"},
		"retained blank":   {Prompt: "first", Answer: " ", Outcome: "completed", Retained: true, Replies: []PriorReply{{Text: " "}}},
		"retained calls":   {Prompt: "first", Outcome: "completed", Retained: true, Replies: calls},
		"summarized calls": {Prompt: "first", Outcome: "completed", Replies: calls},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, scripted(reply("ok", soma.StopEnd, nil)))
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := RunConversation(ctx, f.config(), "r", []Turn{prior}, "second", nil)
			if err != nil || res.Text != "ok" {
				t.Fatalf("result = %+v, err = %v", res, err)
			}
			msgs := requestMessages(f, 0)
			assertSendable(t, msgs)
			n := len(msgs)
			if msgs[0].Text() != "first" || msgs[n-1].Text() != "second" || msgs[n-2].Role != soma.RoleAssistant ||
				!strings.Contains(msgs[n-2].Text(), "completed without a written answer") {
				t.Fatalf("messages = %+v", msgs)
			}
		})
	}
}

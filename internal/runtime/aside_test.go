package runtime_test

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAsideAnswersFromTheConversationWhetherIdleOrWorking(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "remember teal", Model: gateway.model()})

	ask := func(prompt, ofRun string) {
		t.Helper()
		var seen events
		req := runtime.Request{Prompt: prompt, Model: gateway.model(), Conversation: first.ConversationID, Aside: true, RequestID: prompt}
		res, err := rt.Run(deadline(t), req, seen.observe)
		if err != nil || res.Outcome != inference.OutcomeCompleted {
			t.Fatalf("%s = %+v, %v", prompt, res, err)
		}
		side := seen.accepted(t)
		if side.ConversationID == first.ConversationID || side.SideOf != ofRun || side.SideKind != runtime.SideFollowUp {
			t.Errorf("%s accepted = %+v, want a side run of %s", prompt, side, ofRun)
		}
		lifeWantTextOnly(t, gateway, rt, res.RunID, prompt, &seen)
		sent := sideChatRequest(t, gateway, prompt)
		if !lifeContains(sent, "remember teal") || !lifeContains(sent, "answer to remember teal") {
			t.Errorf("%s lacks the conversation", prompt)
		}
		if ofRun == first.RunID && lifeContains(sent, "[working]") {
			t.Errorf("%s calls a finished run live", prompt)
		}
		_, err = rt.Run(deadline(t), req, nil)
		if dup := lifeRefusal(t, err, runtime.RefusedDuplicate); dup.RunID != res.RunID {
			t.Errorf("resend = %+v, want run %s", dup, res.RunID)
		}
	}
	ask("idle aside", first.RunID)
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model(), Conversation: first.ConversationID, NextTurn: true}, g)
	ask("busy aside", run.seen.accepted(t).RunID)
	if done, err := run.finish(t, g); err != nil || done.Text != "held done" {
		t.Fatalf("primary = %+v, %v", done, err)
	}

	lifeComplete(t, rt, runtime.Request{Prompt: "carry on", Model: gateway.model(), Conversation: first.ConversationID, NextTurn: true})
	if next := sideChatRequest(t, gateway, "carry on"); lifeContains(next, "idle aside") || lifeContains(next, "busy aside") {
		t.Error("an aside entered the conversation")
	}
	if turns, err := rt.Turns(t.Context(), first.ConversationID); err != nil || len(turns) != 3 {
		t.Errorf("conversation = %d turns, %v; want 3", len(turns), err)
	}
}

func TestAsideRefusesAgentOptions(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := lifeNoGateway(t)
	base := runtime.Request{Prompt: "q", Model: gateway.model(), Conversation: "conv", Aside: true}
	for name, change := range map[string]func(*runtime.Request){
		"no conversation": func(r *runtime.Request) { r.Conversation = "" },
		"next turn":       func(r *runtime.Request) { r.NextTurn = true },
		"retention":       func(r *runtime.Request) { r.Retain = true },
		"budget":          func(r *runtime.Request) { r.Model = withBudget(r.Model) },
		"background":      func(r *runtime.Request) { r.Background = true },
		"axon mcp":        func(r *runtime.Request) { r.AxonMCP = "/axon" },
	} {
		t.Run(name, func(t *testing.T) {
			req := base
			change(&req)
			_, err := rt.Run(deadline(t), req, nil)
			lifeInputError(t, err, "aside")
			if err != nil && !strings.Contains(err.Error(), "nothing was started or sent") {
				t.Errorf("error = %v", err)
			}
		})
	}
}

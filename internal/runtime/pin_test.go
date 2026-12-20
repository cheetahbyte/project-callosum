package runtime_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// TestLifePinnedFollowUpNeverContinuesTheConversation: a client that shows
// a working run pins its question to that run. Once the run has ended, or
// when another run is the live one, the question is refused before
// anything is sent instead of becoming the conversation's next turn.
func TestLifePinnedFollowUpNeverContinuesTheConversation(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	live := run.seen.accepted(t)
	pinned := runtime.Request{Prompt: "how is it going", Model: gateway.model(), Conversation: live.ConversationID, FollowUpDuring: live.RunID}

	_, follow := lifeComplete(t, rt, pinned)
	if follow.SideKind != runtime.SideFollowUp || follow.SideOf != live.RunID || follow.ConversationID == live.ConversationID {
		t.Errorf("pinned follow-up accepted = %+v, live run %+v", follow, live)
	}

	sent := len(gateway.requests())
	other := pinned
	other.FollowUpDuring = follow.RunID // a run, but not the conversation's live one
	_, err := rt.Run(deadline(t), other, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedFollowUp); refusal.RunID != follow.RunID {
		t.Errorf("refusal for another run = %+v", refusal)
	}

	if done, doneErr := run.finish(t, g); doneErr != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, doneErr)
	}
	_, err = rt.Run(deadline(t), pinned, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedFollowUp); refusal.RunID != live.RunID {
		t.Errorf("refusal after the run ended = %+v", refusal)
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after refusals = %d, want %d", got, sent)
	}
	turns, err := rt.Turns(t.Context(), live.ConversationID)
	if err != nil || len(turns) != 1 {
		t.Errorf("the refused question continued the conversation: %d turns, %v", len(turns), err)
	}
}

func TestLifePinnedFollowUpNeedsItsConversation(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := lifeNoGateway(t)
	for name, req := range map[string]runtime.Request{
		"no conversation":    {Prompt: "q", Model: gateway.model(), FollowUpDuring: "run"},
		"with a budget":      {Prompt: "q", Model: withBudget(gateway.model()), Conversation: "c", FollowUpDuring: "run"},
		"with retention":     {Prompt: "q", Model: gateway.model(), Conversation: "c", FollowUpDuring: "run", Retain: true},
		"with context limit": {Prompt: "q", Model: gateway.model(), Conversation: "c", FollowUpDuring: "run", MaxContextBytes: 1200},
	} {
		_, err := rt.Run(deadline(t), req, nil)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		lifeInputError(t, err, "follow_up")
	}
}

// TestLifeNextTurnIsRefusedWhileTheConversationWorks: a client that only
// continues conversations (a host) asks for the next turn; while the
// conversation's latest run is live the message is refused before
// anything is sent, never answered as a follow-up, and once the run ended
// the same request continues the conversation.
func TestLifeNextTurnIsRefusedWhileTheConversationWorks(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	live := run.seen.accepted(t)
	next := runtime.Request{Prompt: "and then", Model: gateway.model(), Conversation: live.ConversationID, NextTurn: true, RequestID: "next-1"}

	sent := len(gateway.requests())
	_, err := rt.Run(deadline(t), next, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedConversationLive); refusal.RunID != live.RunID || refusal.Conversation != live.ConversationID {
		t.Errorf("refusal while live = %+v, live run %+v", refusal, live)
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after the refusal = %d, want %d", got, sent)
	}

	if done, doneErr := run.finish(t, g); doneErr != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, doneErr)
	}
	_, turn := lifeComplete(t, rt, next)
	if turn.ConversationID != live.ConversationID || turn.SideKind != "" || turn.FollowsRunID != live.RunID {
		t.Errorf("next turn accepted = %+v, live run %+v", turn, live)
	}
}

func TestLifeNextTurnNeedsAConversation(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := lifeNoGateway(t)
	for name, req := range map[string]runtime.Request{
		"no conversation": {Prompt: "q", Model: gateway.model(), NextTurn: true},
		"pinned":          {Prompt: "q", Model: gateway.model(), Conversation: "c", FollowUpDuring: "run", NextTurn: true},
	} {
		if _, err := rt.Run(deadline(t), req, nil); err == nil {
			t.Errorf("%s: accepted", name)
		} else {
			lifeInputError(t, err, "next_turn")
		}
	}
}

func withBudget(c inference.Config) inference.Config {
	c.Budget.MaxRequests = 2
	return c
}

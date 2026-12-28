package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRefusedSteeringReconcilesEndedRunWithoutSendingDraft(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("Start here")
	w.shows("Hello ada.")
	c := w.app.current.Peek()
	w.until("the end of the run", func() bool { return c.live.Peek() == nil })

	ended := c.turns.Peek()[0]
	stale := newTurn(ended.id, ended.prompt)
	stale.runID, stale.sent, stale.started = ended.runID, ended.sent, w.app.ui.Now()
	c.turns.Set([]*turn{stale})
	w.app.begin(c, stale)
	const draft = "  Keep my draft  "
	w.click("Message")
	w.Type(draft)
	w.Key(0, ui.KeyEnter)
	w.until("a steering refusal", func() bool { return c.problem.Peek() != "" })
	if c.live.Peek() != nil || c.draft.Peek() != draft {
		t.Errorf("refusal left live=%t and draft=%q, want no live run and the exact draft", c.live.Peek() != nil, c.draft.Peek())
	}
	if problem := c.problem.Peek(); strings.Contains(problem, "not_steerable") || strings.Contains(problem, "409") {
		t.Errorf("showed a raw refusal: %q", problem)
	}
	w.shows("Hello ada.")
	view, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Steering) != 0 || len(f.soma.Turns()) != 1 {
		t.Fatalf("refusal must not send anything: %+v, %v", view.Turns, err)
	}

	w.click("Message")
	w.Key(0, ui.KeyEnter)
	w.until("the explicitly sent reply", func() bool {
		turns := c.turns.Peek()
		return len(turns) == 2 && turns[1].done.Peek()
	})
	view, err = f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 2 || view.Turns[1].Prompt != "Keep my draft" || len(f.soma.Turns()) != 2 {
		t.Fatalf("explicitly sending the draft should start exactly one turn: %+v, %v", view.Turns, err)
	}
}

func TestPendingSteeringDoesNotDuplicateOrClearNewDraft(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("Start here")
	c := w.app.current.Peek()
	w.until("the accepted reply", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })

	c.draft.Set("One correction")
	w.app.submit(c)
	w.app.submit(c)
	w.app.optionEnter(c)
	c.draft.Set("Still writing")
	w.until("confirmed steering", func() bool { return len(c.live.Peek().steering.Peek()) == 1 })
	if c.draft.Peek() != "Still writing" {
		t.Fatalf("the receipt cleared the newer draft: %q", c.draft.Peek())
	}
	release()
	w.until("the end of the run", func() bool { return c.live.Peek() == nil })
	view, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Steering) != 1 || view.Turns[0].Steering[0].Content != "One correction" {
		t.Fatalf("expected exactly one correction and no queued turn: %+v, %v", view.Turns, err)
	}
}

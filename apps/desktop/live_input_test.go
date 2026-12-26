package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestIdleSideCommandPreservesQuestion(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("/side What is running?")
	w.shows("Start a reply first, or send your question without /side.")
	if w.app.current.Peek().draft.Peek() != "/side What is running?" || len(f.soma.Turns()) != 0 {
		t.Fatal("idle side question was consumed")
	}
}

func TestOptionEnterStartsOrdinaryTurnWhenIdle(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.click("Message")
	w.Type("An ordinary message")
	w.Key(ui.Alt, ui.KeyEnter)
	w.shows("Hello ada.")
	if len(f.soma.Turns()) != 1 {
		t.Fatalf("received %d requests", len(f.soma.Turns()))
	}
}

func TestOptionEnterQueuesRatherThanSteering(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("First task")
	c := w.app.current.Peek()
	w.until("accepted", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })
	w.click("Message")
	w.Type("Check the result")
	w.Key(ui.Alt, ui.KeyEnter)
	w.shows("Queued")
	w.shows("Check the result")
	w.snapshot("queued-live")
	if len(c.live.Peek().steering.Peek()) != 0 || c.draft.Peek() != "" {
		t.Fatal("wrong live delivery")
	}
	release()
	w.until("queued answer", func() bool {
		w.Advance(100 * time.Millisecond)
		return len(c.turns.Peek()) == 2 && c.turns.Peek()[1].done.Peek()
	})
	view, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 2 || len(view.Turns[0].Steering) != 0 || view.Turns[1].Prompt != "Check the result" || len(f.soma.Turns()) != 2 {
		t.Fatalf("unexpected queued turns: %+v %v", view.Turns, err)
	}
}

func TestHeldQueueSurvivesReopeningAndWaitsForSendNow(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("Stop here")
	c := w.app.current.Peek()
	w.until("accepted", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })
	w.click("Message")
	w.Type("Original request")
	w.Key(ui.Alt, ui.KeyEnter)
	w.shows("Queued")
	w.click("Edit")
	w.click("Queued message")
	w.Key(ui.Cmd, ui.KeyA)
	w.Type("New request")
	w.Key(0, ui.KeyEnter)
	w.shows("New request")
	w.click("Stop")
	w.until("held after cancellation", func() bool { w.Advance(100 * time.Millisecond); _, ok := w.Find("Send now"); return ok })
	again := f.open()
	again.shows("Stop here")
	again.click("Stop here")
	again.shows("Send now")
	if len(f.soma.Turns()) != 0 {
		t.Fatal("a held message started automatically")
	}
	saved, err := f.back.runtime(f.project).ReadQueue(t.Context(), c.id.Peek())
	if err != nil || len(saved.Messages) != 1 || saved.Messages[0].State != "held" || saved.Messages[0].RunID != "" || saved.Messages[0].Message != "New request" {
		t.Fatalf("held queue: %+v %v", saved, err)
	}
	release()
	again.click("Send now")
	again.until("released turn", func() bool { again.Advance(100 * time.Millisecond); return again.HasText("Hello ada.") })
	view, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 2 || view.Turns[1].Prompt != "New request" {
		t.Fatalf("release: %+v %v", view.Turns, err)
	}
}

func TestDiscardQueuedMessagePreservesDraft(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("First task")
	c := w.app.current.Peek()
	w.until("accepted", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })
	w.click("Message")
	w.Type("Cancel this later")
	w.Key(ui.Alt, ui.KeyEnter)
	w.shows("Queued")
	w.click("Message")
	w.Type("A new draft")
	w.click("Discard queued message")
	w.until("discarded", func() bool { return !w.HasText("Queued") })
	release()
	w.shows("Hello ada.")
	if c.draft.Peek() != "A new draft" || len(f.soma.Turns()) != 1 {
		t.Fatal("discard sent a request or lost the draft")
	}
}

func TestBareSideOpensFocusedTabWithoutSending(t *testing.T) {
	f := newFixture(t)
	f.hold()
	w := f.open()
	w.send("Keep working")
	c := w.app.current.Peek()
	w.until("accepted", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })
	w.click("Message")
	w.Type("/side")
	w.Key(ui.Alt, ui.KeyEnter)
	w.shows("Ask a follow-up here without interrupting the main chat")
	if c.draft.Peek() != "" || !w.Focused("Side chat message") || len(c.turns.Peek()) != 1 || len(c.live.Peek().steering.Peek()) != 0 {
		t.Fatal("/side should open an empty tab, not change the main conversation")
	}
	w.SetDark(true)
	w.snapshot("side-command")
}

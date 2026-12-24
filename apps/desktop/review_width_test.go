package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNarrowReviewKeepsComposerUsable(t *testing.T) {
	w := newFixture(t).open()
	w.shows("New chat")
	w.click("Message")
	w.Type("keep my draft")
	w.click("Code Review")
	w.Resize(820, 620)
	w.Advance(time.Second)
	field, ok := w.Find("Message")
	if !ok || field.W < 100 {
		t.Fatalf("no room for draft: %+v", field)
	}
	if !w.HasText("Changes") || !w.HasText("Show sidebar") {
		t.Fatal(w.Texts())
	}
	w.snapshot("compact-review")
	w.Key(ui.Cmd, ui.KeyB)
	w.Advance(time.Second)
	if !w.HasText("New chat") || w.HasText("Hide review") {
		t.Fatal(w.Texts())
	}
	if w.app.current.Peek().draft.Peek() != "keep my draft" {
		t.Fatal("draft lost")
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCompactComposerChoosesSkill(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"check-code", "check-ui"} {
		dir := filepath.Join(".agents", "skills", name)
		if err := os.MkdirAll(filepath.Join(f.project, dir), 0700); err != nil {
			t.Fatal(err)
		}
		f.write(filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: Check changes\n---\nReview the changes.")
	}
	w := f.open()
	w.Advance(time.Second)
	field, _ := w.Find("Message")
	send, _ := w.Find("Send")
	if field.Y+field.H > send.Y || w.HasText("Full access") {
		t.Fatal("a new chat gives the text a row of its own", field, send)
	}
	w.click("Message")
	w.Type("/skill:check")
	w.shows("check-ui")
	w.snapshot("slash-menu")
	w.Key(0, ui.KeyDown)
	w.Key(0, ui.KeyEnter)
	w.Type("please")
	if got := w.app.current.Peek().draft.Peek(); got != "/skill:check-ui please" {
		t.Fatalf("draft: %q", got)
	}
}

func TestComposerCollapsesInAChatAndGrowsWithTheDraft(t *testing.T) {
	w := newFixture(t).open()
	w.snapshot("new")
	w.send("Start here")
	w.shows("Worked for")
	oneRow := func() bool {
		field, _ := w.Find("Message")
		send, _ := w.Find("Send")
		return field.Y >= send.Y && field.Y+field.H <= send.Y+send.H && field.X+field.W <= send.X
	}
	w.until("one row", oneRow)
	w.snapshot("chat")
	w.click("Message")
	w.Type("first line")
	w.Key(ui.Shift, ui.KeyEnter)
	w.Type("second line")
	w.until("text above the controls", func() bool {
		field, _ := w.Find("Message")
		send, _ := w.Find("Send")
		return field.Y+field.H <= send.Y
	})
	if !w.Focused("Message") || w.app.current.Peek().draft.Peek() != "first line\nsecond line" {
		t.Fatalf("growing lost the focus or the draft: %q", w.app.current.Peek().draft.Peek())
	}
	w.snapshot("multiline")
	w.Key(0, ui.KeyEnter)
	w.until("one row again", oneRow)
}

func TestComposerActionsChooseSkillWithoutLosingDraft(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(".agents", "skills", "check-ui")
	if err := os.MkdirAll(filepath.Join(f.project, dir), 0700); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(dir, "SKILL.md"), "---\nname: check-ui\ndescription: Check changes\n---\nReview the changes.")
	w := f.open()
	w.click("Message")
	w.Type("Check café")
	w.Key(ui.Shift, ui.KeyEnter)
	w.Type("See details")
	w.click("Composer actions")
	w.shows("check-ui")
	w.Key(0, ui.KeyEscape)
	if got := w.app.current.Peek().draft.Peek(); got != "Check café\nSee details" || w.HasText("/skill:check-ui") {
		t.Fatalf("cancel did not preserve the draft and close the picker: %q", got)
	}
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	w.Type("skill")
	w.click("Choose a skill")
	w.shows("check-ui")
	w.Key(0, ui.KeyEnter)
	w.Type("!")
	if got := w.app.current.Peek().draft.Peek(); got != "/skill:check-ui Check café\nSee details!" {
		t.Fatalf("draft: %q", got)
	}
}

func TestModelPickerKeepsTheDraft(t *testing.T) {
	w := newFixture(t).open()
	w.click("Message")
	w.Type("Keep this draft")
	w.click("Model")
	w.shows("ada-other")
	w.click("ada-other")
	if got := w.app.choiceOf(w.app.current.Peek()).Peek().Model; got != "ada-other" {
		t.Fatalf("model: %q", got)
	}
	if got := w.app.current.Peek().draft.Peek(); got != "Keep this draft" {
		t.Fatalf("draft: %q", got)
	}
}

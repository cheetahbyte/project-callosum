package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCommandPaletteOpensSavedChat(t *testing.T) {
	w := newFixture(t).open()
	w.send("Investigate the garden")
	w.shows("Worked for")
	w.until("saved chat", func() bool { return len(w.app.threads.Peek()) == 1 })
	w.click("New chat")
	w.click("Message")
	w.Type("unsent draft")
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	w.Type("GARDEN")
	w.shows("Investigate the garden")
	w.Key(0, ui.KeyEnter)
	w.shows("Worked for")
	w.click("New chat")
	if got := w.app.current.Peek().draft.Peek(); got != "unsent draft" {
		t.Fatalf("draft after switching chats = %q", got)
	}
}

func TestCommandPaletteHandsOffToSkills(t *testing.T) {
	w := newFixture(t).open()
	w.click("Message")
	w.Type("keep the existing draft")
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	w.Type("choose a skill")
	w.shows("Choose a skill")
	w.Key(0, ui.KeyEnter)
	w.shows("Skills")
	if !w.Focused("Message") || w.app.current.Peek().draft.Peek() != "keep the existing draft" {
		t.Fatal("skill picker did not receive focus without changing the draft")
	}
}

func TestCommandPaletteShortcutTogglesAndClearsQuery(t *testing.T) {
	w := newFixture(t).open()
	w.click("Message")
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	w.Type("unknown chat")
	w.shows("No matching chats, files, or actions")
	w.Key(0, ui.KeyEnter)
	w.Frame()
	if !w.Focused("Search") {
		t.Fatal("enter dismissed the empty palette")
	}
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	if !w.Focused("Message") {
		t.Fatal("toggling the palette did not restore focus")
	}
	w.Key(ui.Cmd, ui.KeyK)
	w.shows("Open folder")
}

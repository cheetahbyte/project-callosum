package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestChatSearchFromHiddenSidebar(t *testing.T) {
	w := newFixture(t).open()
	w.shows("New chat")
	w.click("Message")
	w.Type("keep this draft")
	w.Key(ui.Cmd, ui.KeyB)
	w.Frame()
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	if !w.Focused("Search") {
		t.Fatal("chat search not focused")
	}
	if w.app.sidebarOpen.Peek() {
		t.Fatal("command palette opened the sidebar")
	}
	w.Type("unknown chat")
	w.Frame()
	if !w.HasText("No matching chats, files, or actions") {
		t.Fatal("missing empty search state")
	}
	w.Key(0, ui.KeyEscape)
	w.Frame()
	if !w.Focused("Message") || w.app.current.Peek().draft.Peek() != "keep this draft" {
		t.Fatal("search did not return to draft")
	}
}

func TestCommandPaletteRunsActionWithArrowKeys(t *testing.T) {
	w := newFixture(t).open()
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	w.Type("sett")
	w.shows("Keyboard shortcuts")
	w.Key(0, ui.KeyDown)
	w.Key(0, ui.KeyUp)
	w.Key(0, ui.KeyEnter)
	w.Frame()
	w.shows("General")
	if w.Focused("Search") {
		t.Fatal("command palette remained focused after opening settings")
	}
}

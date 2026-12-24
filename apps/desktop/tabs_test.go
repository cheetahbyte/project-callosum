package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTerminalRunsInTheFolderOfTheChatAndOutlivesItsTab(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.app.shell = []string{"/bin/sh", "-c", `pwd; read line; echo "got $line"; read rest`}
	t.Cleanup(w.app.close)
	w.click("Show tabs")
	w.shows("New tab")
	w.snapshot("new-tab")
	w.click("Open Terminal")
	screen := func() string {
		if len(w.app.terminals) != 1 {
			return ""
		}
		return w.app.terminals[0].Text()
	}
	w.until("the folder", func() bool { return strings.Contains(screen(), filepath.Base(f.project)) })
	w.Type("hello")
	w.Key(0, ui.KeyEnter)
	w.until("typed input", func() bool { return strings.Contains(screen(), "got hello") })
	w.snapshot("terminal")

	w.click("Code Review")
	w.shows("No uncommitted changes")
	w.shows("Terminal tab")
	w.click("Hide tabs")
	w.Key(ui.Cmd, ui.KeyJ)
	w.shows("Changes tab")
	if len(w.app.terminals) != 1 || !strings.Contains(screen(), "got hello") {
		t.Fatalf("the terminal did not keep running: %q", screen())
	}
	w.click("Close Terminal tab")
	if len(w.app.terminals) != 0 {
		t.Error("the closed terminal is still kept")
	}
	w.shows("Uncommitted")
	w.click("Close Changes tab")
	w.until("no tabs", func() bool { return !w.app.tabsOpen.Peek() })
}

func TestTerminalTabClosesWithItsShell(t *testing.T) {
	w := newFixture(t).open()
	w.app.shell = []string{"/bin/sh", "-c", "read line"}
	t.Cleanup(w.app.close)
	w.Key(ui.Cmd, ui.KeyJ)
	w.shows("Terminal tab")
	w.Key(0, ui.KeyEnter)
	w.until("the tab to close", func() bool { return !w.HasText("Terminal tab") })
}

func TestTabsBelongToTheirChat(t *testing.T) {
	w := newFixture(t).open()
	w.send("First")
	w.shows("Worked for")
	w.until("saved chat", func() bool { return len(w.app.threads.Peek()) == 1 })
	w.click("Code Review")
	w.shows("Changes tab")
	w.click("New chat")
	w.shows("Open Terminal")
	if w.HasText("Changes tab") {
		t.Fatal("a new chat shows the tabs of another")
	}
	w.click("First")
	w.shows("Changes tab")
}

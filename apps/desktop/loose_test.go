package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestChatOutsideAProjectKeepsItsOwnFolder(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(f.back.looseDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	loose := f.back.looseDir()
	f.serve(loose)
	f.writing("note.txt")
	w := f.open()
	w.Key(ui.Cmd, ui.KeyK)
	w.Frame()
	w.Type("outside")
	w.shows("New chat outside a project")
	w.click("New chat outside a project")
	w.shows("No project")
	w.send("Take a note")
	w.shows("Both are written.")
	if _, err := os.Stat(filepath.Join(loose, "note.txt")); err != nil {
		t.Errorf("the note is not in the folder of chats without a project: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.project, "note.txt")); err == nil {
		t.Error("the chat changed the project")
	}

	again := f.open()
	again.shows("Take a note")
	again.click("Take a note")
	again.shows("Both are written.")
	again.click("Code Review")
	again.shows("This chat has no project")
	again.click("Hide tabs")
	again.click("New chat")
	again.shows("No project")
	again.snapshot("no-project")
	again.click("Choose project")
	again.click(filepath.Base(f.project))
	again.shows("What should we build in")
}

func TestLooseFolderIsCreatedOnFirstUse(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.click("Choose project")
	w.click("No project")
	if info, err := os.Stat(f.back.looseDir()); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("folder: %v, %v", info, err)
	}
	if w.app.notice.Peek() != "" {
		t.Error(w.app.notice.Peek())
	}
}

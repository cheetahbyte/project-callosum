package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

func hostedFileDraft(t *testing.T, text string) *attachUI {
	t.Helper()
	t.Setenv("PATH", t.TempDir()) // Exercise the real filesystem fallback without requiring fd or fsearch.
	t.Setenv("AXON_HOME", t.TempDir())
	a := &attachUI{localHost: true, editor: tui.NewEditor(nil)}
	a.state.Cwd = t.TempDir()
	a.editor.SetText(text)
	t.Cleanup(a.resetHostedFiles)
	return a
}

func writeHostedFile(t *testing.T, dir, path string) {
	t.Helper()
	p := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func receiveHostedFiles(t *testing.T, a *attachUI) fileResult {
	t.Helper()
	select {
	case r := <-a.hostedFileResults:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("no hosted file search result")
		return fileResult{}
	}
}

func TestHostedFileCompletionInsertsWithoutSubmitting(t *testing.T) {
	for _, key := range []string{"tab", "enter"} {
		t.Run(key, func(t *testing.T) {
			const draft = `review @"report q before lunch`
			a := hostedFileDraft(t, draft)
			writeHostedFile(t, a.state.Cwd, "reports/report quarterly.txt")
			a.editor.SetTextAt(draft, len(`review @"report q`))
			a.updateCommands(tui.Key{})
			a.hostedFilesDone(receiveHostedFiles(t, a))
			if !a.commandKey(tui.Key{Name: key}) {
				t.Fatalf("%s did not accept the file", key)
			}
			const prefix = `review @"reports/report quarterly.txt" `
			if got := a.editor.Text(); got != prefix+"before lunch" || a.editor.Cursor() != len(prefix) {
				t.Fatalf("completed draft = %q, cursor = %d", got, a.editor.Cursor())
			}
		})
	}
}

func TestHostedFileCompletionUsesTheHighlightedPath(t *testing.T) {
	a := hostedFileDraft(t, "@doc")
	writeHostedFile(t, a.state.Cwd, "doc-a.txt")
	writeHostedFile(t, a.state.Cwd, "doc-b.txt")
	a.updateCommands(tui.Key{})
	a.hostedFilesDone(receiveHostedFiles(t, a))
	if !a.commandKey(tui.Key{Name: "down"}) || !a.commandKey(tui.Key{Name: "tab"}) || a.editor.Text() != "@doc-b.txt " {
		t.Fatalf("selection completed to %q, want second path", a.editor.Text())
	}
}

func TestHostedFileCompletionDoesNotWaitForFd(t *testing.T) {
	a := hostedFileDraft(t, "@doc")
	fd := filepath.Join(os.Getenv("PATH"), "fd")
	if err := os.WriteFile(fd, []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o500); err != nil {
		t.Fatal(err)
	}
	returned := make(chan struct{})
	go func() {
		a.updateCommands(tui.Key{})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		// Synchronize with the loop before cleanup even if it blocked.
		<-returned
		t.Fatal("editor update waited for external file search")
	}
	if !a.commandKey(tui.Key{Name: "esc"}) {
		t.Fatal("Esc did not dismiss pending file search")
	}
	a.hostedFilesDone(receiveHostedFiles(t, a))
	a.updateCommands(tui.Key{})
	if a.menu != nil || a.commandKey(tui.Key{Name: "esc"}) {
		t.Fatal("dismissed search returned for the unchanged draft")
	}
}

func TestHostedFileCompletionDropsOutdatedResults(t *testing.T) {
	for _, change := range []string{"query", "directory"} {
		t.Run(change, func(t *testing.T) {
			a := hostedFileDraft(t, "@old")
			writeHostedFile(t, a.state.Cwd, "old.txt")
			writeHostedFile(t, a.state.Cwd, "new.txt")
			a.updateCommands(tui.Key{})
			old := receiveHostedFiles(t, a)
			want := "@new.txt "
			if change == "query" {
				a.editor.SetText("@new")
			} else {
				a.state.Cwd = t.TempDir()
				writeHostedFile(t, a.state.Cwd, "older.txt")
				want = "@older.txt "
			}
			a.updateCommands(tui.Key{})
			a.hostedFilesDone(old)
			if a.menu != nil {
				t.Fatal("outdated file results became selectable")
			}
			a.hostedFilesDone(receiveHostedFiles(t, a))
			if !a.commandKey(tui.Key{Name: "tab"}) || a.editor.Text() != want {
				t.Fatalf("latest search completed to %q, want %q", a.editor.Text(), want)
			}
		})
	}
}

func TestHostedFileCompletionLeavesRemoteDraftsAlone(t *testing.T) {
	a := hostedFileDraft(t, "@readme")
	a.localHost = false
	writeHostedFile(t, a.state.Cwd, "readme.txt")
	a.updateCommands(tui.Key{})
	if a.menu != nil || a.commandKey(tui.Key{Name: "esc"}) {
		t.Fatal("remote draft got local file completion")
	}
}

func TestHostedFileCompletionOffersEnabledAgents(t *testing.T) {
	a := hostedFileDraft(t, "@rev")
	writeHostedFile(t, a.state.Cwd, "review.txt")
	agents := filepath.Join(os.Getenv("AXON_HOME"), "agents")
	writeHostedFile(t, agents, "reviewer.md")
	if err := os.WriteFile(filepath.Join(agents, "revoked.md"), []byte("---\nenabled: false\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.updateCommands(tui.Key{})
	a.hostedFilesDone(receiveHostedFiles(t, a))
	if a.menu == nil {
		t.Fatal("no menu for the @ token")
	}
	var labels []string
	for i := 0; i < 3; i++ {
		it, _ := a.menu.Selected()
		labels = append(labels, it.Label)
		a.menu.Move(1)
	}
	// Move stops at the last entry, so a third label repeats the second.
	if labels[0] != "reviewer (agent)" || labels[1] != "review.txt" || labels[2] != "review.txt" {
		t.Fatalf("menu %q, want the enabled agent, then the file", labels)
	}
	a.menu.Move(-2)
	if !a.commandKey(tui.Key{Name: "tab"}) || a.editor.Text() != "@agent-reviewer " {
		t.Fatalf("agent completed to %q", a.editor.Text())
	}

	a = hostedFileDraft(t, "@rev")
	off := false
	a.localSettings.Subagents = &off
	writeHostedFile(t, filepath.Join(os.Getenv("AXON_HOME"), "agents"), "reviewer.md")
	a.updateCommands(tui.Key{})
	a.hostedFilesDone(receiveHostedFiles(t, a))
	if a.menu != nil {
		if it, _ := a.menu.Selected(); it.Label == "reviewer (agent)" {
			t.Fatal("agents offered with subagents off")
		}
	}
}

func TestCDArgumentCompletesDirectoriesOnlyWhenEnabled(t *testing.T) {
	a := hostedFileDraft(t, "/cd proj")
	a.updateCommands(tui.Key{})
	if a.menu != nil || a.hostedFiles.source != nil {
		t.Fatal("/cd completion without the changeDirectory setting")
	}
	a.localSettings.ChangeDirectory = true
	a.updateCommands(tui.Key{})
	if !a.hostedFiles.cd {
		t.Fatal("the /cd argument did not start a directory search")
	}
	a.hostedFilesDone(receiveHostedFiles(t, a))
	if it, ok := a.menu.Selected(); !ok || it.Label != noDirSearch || !it.Note {
		t.Fatalf("without fsearch the menu shows %+v, want the note", it)
	}
	if !a.commandKey(tui.Key{Name: "enter"}) || a.editor.Text() != "/cd proj" || a.menu != nil {
		t.Fatalf("the note changed the draft to %q or stayed open", a.editor.Text())
	}
	a.updateCommands(tui.Key{})
	if a.menu != nil {
		t.Fatal("the dismissed note returned for the unchanged draft")
	}
}

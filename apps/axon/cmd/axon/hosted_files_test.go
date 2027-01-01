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
	a := &attachUI{editor: tui.NewEditor(nil)}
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

func TestCDArgumentStartsNoFileSearch(t *testing.T) {
	a := hostedFileDraft(t, "/cd @proj")
	a.client = &directorySession{}
	writeHostedFile(t, a.state.Cwd, "project.txt")
	a.updateCommands(tui.Key{})
	if a.menu != nil || a.hostedFiles.source != nil {
		t.Fatal("the argument of /cd was completed as a file")
	}
}

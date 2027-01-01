package main

import (
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func hostedShortcutUI() *attachUI {
	return &attachUI{
		localHost:  true,
		term:       &tui.Terminal{},
		screen:     tui.NewScreen(nil),
		editor:     tui.NewEditor(nil),
		md:         tui.NewMarkdown(80),
		width:      80,
		rpcResults: make(chan attachRPCResult, 1),
	}
}

func TestHostedShortcutCtrlEEditsTheDraft(t *testing.T) {
	a := hostedShortcutUI()
	a.editor.SetTextAt("first line\nsecond", 1)
	a.key(tui.Key{Name: "ctrl+e"})
	a.key(tui.Key{Rune: '!'})
	if got := a.editor.Text(); got != "first line!\nsecond" {
		t.Fatalf("draft after Ctrl+E = %q", got)
	}
}

func TestHostedShortcutCtrlEStillDetachesRemote(t *testing.T) {
	a := hostedShortcutUI()
	a.localHost = false
	a.editor.SetText("a remote draft")
	a.key(tui.Key{Name: "ctrl+e"})
	if !a.quitting {
		t.Fatal("remote client stayed attached")
	}
}

func TestHostedShortcutRunOnWithoutGliaOffersOnlyLocal(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	a := hostedShortcutUI()
	a.key(tui.Key{Name: "ctrl+e"})
	if a.picker == nil {
		t.Fatal("Ctrl+E did not open Run on")
	}
	a.key(tui.Key{Name: "down"})
	if item, ok := a.picker.Selected(); !ok || item.Label != "Local" || !item.Mark {
		t.Fatalf("selected environment = %#v; want Local as the only option", item)
	}
}

func TestHostedShortcutNewSandboxDefaultsToCancel(t *testing.T) {
	a := hostedShortcutUI()
	loadHostedShortcutRunOn(t, a)
	a.key(tui.Key{Name: "down"})
	a.key(tui.Key{Name: "enter"})
	if a.picker == nil {
		t.Fatal("selecting New sandbox did not open a confirmation")
	}
	if item, ok := a.picker.Selected(); !ok || item.Label != "Cancel" {
		t.Fatalf("selected confirmation = %#v; want Cancel", item)
	}
}

func TestHostedShortcutDismissedRunOnStaysClosed(t *testing.T) {
	a := hostedShortcutUI()
	withHostedShortcutGlia(t, a)
	a.key(tui.Key{Name: "ctrl+e"})
	a.key(tui.Key{Name: "esc"})
	finishHostedShortcutRPC(t, a)
	if a.picker != nil {
		t.Fatal("a late Glia list reopened the dismissed picker")
	}
}

func loadHostedShortcutRunOn(t *testing.T, a *attachUI) {
	t.Helper()
	withHostedShortcutGlia(t, a)
	a.key(tui.Key{Name: "ctrl+e"})
	finishHostedShortcutRPC(t, a)
}

func withHostedShortcutGlia(t *testing.T, a *attachUI) {
	t.Helper()
	dir := t.TempDir()
	glia := filepath.Join(dir, "glia")
	const fakeGlia = `#!/bin/sh
[ "$*" = "list --json" ] || exit 2
printf '%s\n' '[{"id":"swift-fox"}]'
`
	if err := os.WriteFile(glia, []byte(fakeGlia), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	a.startHostedKeys()
	t.Cleanup(a.stopHostedKeys)
}

func finishHostedShortcutRPC(t *testing.T, a *attachUI) {
	t.Helper()
	select {
	case r := <-a.rpcResults:
		if r.err != nil {
			t.Fatal(r.err)
		}
		r.fn()
	case <-time.After(5 * time.Second):
		t.Fatal("no Run on result")
	}
}

func TestHostedShortcutPasteAttachesImage(t *testing.T) {
	a := hostedShortcutUI()
	path := filepath.Join(t.TempDir(), "image.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	a.key(tui.Key{Paste: path})
	if imgs := a.editor.TakeAttachments(); len(imgs) != 1 || imgs[0].Name != "image.png" || imgs[0].Width != 2 {
		t.Fatalf("unexpected attached images: %#v", imgs)
	}
	if got := a.editor.Text(); got != "" {
		t.Fatalf("image path leaked into draft: %q", got)
	}
}

func TestHostedShortcutEditorReturnsSavedDraft(t *testing.T) {
	a := hostedShortcutUI()
	a.editor.SetText("original")
	if err := a.editor.AddAttachment(core.Image{Name: "image.png"}); err != nil {
		t.Fatal(err)
	}
	path, err := writeHostedDraft(a.editor.Text())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", `printf '\r\nnew line\r\n' >> "$1"`, "editor", path)
	a.finishHostedExternal(runHostedExternalCommand(cmd, path, ""))
	if imgs := a.editor.TakeAttachments(); len(imgs) != 1 || imgs[0].Name != "image.png" {
		t.Fatalf("editor dropped the existing attachment: %#v", imgs)
	}
	if got := a.editor.Text(); got != "original\nnew line" {
		t.Fatalf("draft after editing = %q", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("temporary editor file still exists (stat error %v)", err)
	}
}

func TestHostedShortcutEditorFailureKeepsDraft(t *testing.T) {
	a := hostedShortcutUI()
	a.editor.SetText("original")
	path, err := writeHostedDraft(a.editor.Text())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", `printf 'discard me' > "$1"; exit 1`, "editor", path)
	a.finishHostedExternal(runHostedExternalCommand(cmd, path, ""))
	if got := a.editor.Text(); got != "original" {
		t.Fatalf("failed editor changed draft to %q", got)
	}
}

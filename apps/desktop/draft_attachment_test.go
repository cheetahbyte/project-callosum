package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func draftFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestComposerAcceptsDropsAcrossItsChildren(t *testing.T) {
	for _, tc := range []struct {
		name string
		view func(*app, *chat)
	}{
		{"assistant", func(a *app, c *chat) { a.messengerComposer(c) }},
		{"menu bar", func(a *app, c *chat) { a.messengerField(c, true) }},
		{"project", func(a *app, c *chat) { a.composerView(c) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newChat()
			c.id.Set("saved")
			a := newApp(t.Context(), nil, &config{})
			fromChooser := draftFile(t, "from chooser.txt")
			a.chooseFiles = func(done func([]string)) { done([]string{fromChooser}) }
			w := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { tc.view(a, c) })
			}, 530, 400)
			attach := "Attach files"
			if tc.name == "project" {
				attach = "Composer actions"
			}
			for _, label := range []string{"Message", attach, "Send"} {
				r, ok := w.Find(label)
				if !ok {
					t.Fatalf("no %s", label)
				}
				at := r.Center()
				if !w.DragFiles(at) {
					t.Fatalf("drop rejected over %s", label)
				}
				w.Frame()
				if !w.HasText("Drop files to attach") {
					t.Fatalf("no drop hint over %s", label)
				}
				w.DragFilesOut()
				w.Frame()
				if w.HasText("Drop files to attach") {
					t.Fatal("drop hint stayed after leaving")
				}
				path := draftFile(t, label+".mov")
				if !w.DropFiles(at, path, path) || !slices.Contains(c.files.Peek(), path) {
					t.Fatalf("file dropped over %s was not added", label)
				}
				w.Frame()
				if w.HasText("Drop files to attach") {
					t.Fatal("drop hint stayed after dropping")
				}
			}
			if len(c.files.Peek()) != 3 || w.DropFiles(ui.Point{X: 250, Y: 380}, fromChooser) {
				t.Fatalf("duplicate or out-of-composer drop: %v", c.files.Peek())
			}
			if tc.name == "project" {
				if err := w.Click("Composer actions"); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Click("Attach files"); err != nil || !slices.Contains(c.files.Peek(), fromChooser) {
				t.Fatalf("chooser stopped working: %v", err)
			}
			if err := w.Click("Remove from chooser.txt"); err != nil || slices.Contains(c.files.Peek(), fromChooser) {
				t.Fatalf("remove failed: %v", err)
			}
		})
	}
}

func TestComposerPastesFilesImagesAndText(t *testing.T) {
	c := newChat()
	a := newApp(t.Context(), nil, &config{})
	t.Cleanup(a.close)
	w := ui.NewTester(func() { a.messengerField(c, false).Focus() }, 530, 300)
	path := draftFile(t, "photo.jpg")
	files, err := transfer.FileData(path)
	if err != nil {
		t.Fatal(err)
	}
	w.SetClipboardData(files)
	if !w.Command("paste") || !slices.Equal(c.files.Peek(), []string{path}) || c.draft.Peek() != "" {
		t.Fatal("pasted file did not become an attachment")
	}
	var picture bytes.Buffer
	if encodeErr := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 1, 1))); encodeErr != nil {
		t.Fatal(encodeErr)
	}
	w.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, picture.Bytes()))))
	if !w.Command("paste") || len(c.files.Peek()) != 2 {
		t.Fatal("pasted image did not become an attachment")
	}
	got, err := os.ReadFile(c.files.Peek()[1])
	if err != nil || !bytes.Equal(got, picture.Bytes()) {
		t.Fatalf("pasted image changed: %v", err)
	}
	w.SetClipboard("some text")
	if !w.Command("paste") || c.draft.Peek() != "some text" {
		t.Fatal("ordinary paste did not enter text")
	}
}

func TestDraftAttachmentsKeepValidFilesAndReportLimits(t *testing.T) {
	c := newChat()
	large := draftFile(t, "large.mov")
	if err := os.Truncate(large, attachment.MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	file := draftFile(t, "notes.txt")
	addFiles(c, []string{large, t.TempDir(), file})
	if !slices.Equal(c.files.Peek(), []string{file}) || !strings.Contains(c.attachmentProblem.Peek(), "larger than") || !strings.Contains(c.attachmentProblem.Peek(), "not a regular file") {
		t.Fatalf("unexpected draft: %v, %s", c.files.Peek(), c.attachmentProblem.Peek())
	}
	for i := 0; i < attachment.MaxFiles; i++ {
		addFiles(c, []string{draftFile(t, "clip.mp4")})
	}
	if len(c.files.Peek()) != attachment.MaxFiles || c.attachmentProblem.Peek() != attachmentLimit() {
		t.Fatal("attachment limit was not enforced")
	}
}

func TestDraftAttachmentsDoNotSteerAndAreRestoredAfterRefusal(t *testing.T) {
	a, c, turn := &app{}, newChat(), newTurn(1, "sent")
	c.live.Set(turn)
	c.draft.Set("Look at this file")
	next, prev := draftFile(t, "next.mov"), draftFile(t, "previous.txt")
	addFiles(c, []string{next})
	a.submit(c)
	if c.draft.Peek() == "" || !strings.Contains(c.attachmentProblem.Peek(), "current reply") || !slices.Equal(c.files.Peek(), []string{next}) {
		t.Fatal("draft with files did not wait for the live reply")
	}
	a.returnMessage(c, turn, wire.StartRequest{Prompt: "old prompt", Attachments: []string{prev}}, "refused")
	if !slices.Equal(c.files.Peek(), []string{prev, next}) || c.draft.Peek() != "Look at this file" {
		t.Fatalf("refusal lost draft contents: %v, %q", c.files.Peek(), c.draft.Peek())
	}
}

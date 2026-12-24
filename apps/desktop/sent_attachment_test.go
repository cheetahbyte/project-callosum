package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestSentAttachmentTilesUpdateFromSavedMetadata(t *testing.T) {
	a := &app{}
	c := newChat()
	turn := newTurn(1, "Look at these")
	turn.files = baseNames([]string{"/one/same.png", "/two/same.png", "/three/movie.mp4", "/four/notes.txt"})
	previewed := false
	view := ui.NewTester(func() {
		a.sentAttachmentTiles(c, turn, func(string, []byte) error { previewed = true; return nil })
	}, 380, 240)
	view.Frame()
	if !view.HasText("Image · Awaiting saved copy") || !view.HasText("Video · Awaiting saved copy") || !view.HasText("File · Awaiting saved copy") {
		t.Fatalf("optimistic tiles: %v", view.Texts())
	}
	if r, ok := view.Find("Preview movie.mp4"); ok {
		view.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	}
	if previewed {
		t.Fatal("an unsaved file was previewed")
	}
	turn.sentFiles.Set([]runtime.AttachmentItem{
		{Name: "same.png", MIME: "image/png", Size: 2048},
		{Name: "same.png", MIME: "image/png", Size: 37},
		{Name: "movie.mp4", MIME: "video/mp4", Size: 3 << 20},
		{Name: "notes.txt", MIME: "text/plain", Size: 12},
	})
	view.Frame()
	for _, text := range []string{"Image · 2.0 KiB", "Image · 37 B", "Video · 3.0 MiB", "File · 12 B"} {
		if !view.HasText(text) {
			t.Errorf("missing %q in %v", text, view.Texts())
		}
	}
}

func TestSentAttachmentPreviewSurvivesDeletingOriginal(t *testing.T) {
	for _, source := range []string{"project", "local assistant", "paired assistant"} {
		t.Run(source, func(t *testing.T) {
			f := newFixture(t)
			var w *window
			var chatLabel string
			var b *box
			switch source {
			case "project":
				w = f.open()
			case "local assistant":
				f.assistant()
				w, chatLabel = f.open(), "callo"
			case "paired assistant":
				b = f.box()
				w, chatLabel = f.paired(b), "mini on MiniPC"
			}
			if chatLabel != "" {
				w.shows(chatLabel)
				w.click(chatLabel)
			}
			f.write("notes.txt", "the saved bytes")
			original := filepath.Join(f.project, "notes.txt")
			w.app.current.Peek().files.Set([]string{original})
			w.send("Read these notes")
			w.shows("notes.txt")
			w.until("the saved reply", func() bool {
				c := w.app.current.Peek()
				return c.id.Peek() != "" && c.live.Peek() == nil && w.HasText("Hello ada.")
			})
			if err := os.Remove(original); err != nil {
				t.Fatal(err)
			}
			c := w.app.current.Peek()
			l := w.app.link(c)
			saved, err := w.app.read(l)
			if err != nil || len(saved.Turns) != 1 || len(saved.Turns[0].Attachments) != 1 {
				t.Fatalf("saved turn: %+v, %v", saved, err)
			}
			item := saved.Turns[0]
			if source == "paired assistant" && item.Attachments[0].Path != "" {
				t.Fatal("a paired transcript exposed a host path")
			}
			for _, turn := range []*turn{w.app.current.Peek().turns.Peek()[0], savedTurn(1, item)} {
				var gotName, gotData string
				view := &window{t: t, Tester: ui.NewTester(func() {
					w.app.sentAttachmentTiles(c, turn, func(name string, data []byte) error {
						gotName, gotData = name, string(data)
						return nil
					})
				}, 400, 180)}
				view.shows("notes.txt")
				view.click("Preview notes.txt")
				view.until("bytes from the saved copy", func() bool { return gotName != "" })
				if gotName != "notes.txt" || gotData != "the saved bytes" {
					t.Fatalf("previewed %q: %q", gotName, gotData)
				}
			}
			if b != nil {
				turn := savedTurn(1, item)

				b.stop()
				view := &window{t: t, Tester: ui.NewTester(func() {
					w.app.sentAttachmentTiles(c, turn, func(string, []byte) error {
						t.Error("an offline host must not preview a local file")
						return nil
					})
				}, 400, 180)}
				view.shows("notes.txt")
				view.click("Preview notes.txt")
				view.shows("Can’t preview · Click to retry")
			}
		})
	}
}

func TestSentAttachmentLocalPathMustBeAnIntactSavedCopy(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(original, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := attachment.Read([]string{original})
	if err != nil {
		t.Fatal(err)
	}
	if err := attachment.Save(dir, files); err != nil {
		t.Fatal(err)
	}
	item := runtime.AttachmentItem{Name: "notes.txt", Size: 4, Path: files[0].Path(dir)}
	if data, err := readLocalSentFile(dir, item); err != nil || string(data) != "safe" {
		t.Fatalf("saved copy = %q, %v", data, err)
	}
	for _, path := range []string{original, files[0].Path(t.TempDir()), item.Path + "/.."} {
		bad := item
		bad.Path = path
		if _, err := readLocalSentFile(dir, bad); err == nil {
			t.Errorf("opened a noncanonical path: %q", path)
		}
	}
	if err := os.WriteFile(item.Path, []byte("edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocalSentFile(dir, item); err == nil {
		t.Fatal("opened modified saved bytes")
	}
	if err := errors.Join(os.Remove(item.Path), os.Symlink(original, item.Path)); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocalSentFile(dir, item); err == nil {
		t.Fatal("opened a symlink to bytes matching the original")
	}
}

func TestSentAttachmentPreviewStaysInPrivateDirectory(t *testing.T) {
	parent := t.TempDir()
	for _, name := range []string{"../../secret.png", "..", "file://host/a.mov", "notes.txt"} {
		path, remove, err := stageSentFile(parent, name, []byte("copy"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(remove)
		dir := filepath.Dir(path)
		if filepath.Dir(dir) != parent {
			t.Fatalf("preview escaped its private directory: %q", path)
		}
		for p, mode := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
			info, err := os.Stat(p)
			if err != nil || info.Mode().Perm() != mode {
				t.Fatalf("bad permissions for %q: %v, %v", p, info, err)
			}
		}
		if filepath.Ext(path) != filepath.Ext(name) && name != ".." {
			t.Errorf("extension changed for %q to %q", name, path)
		}
		remove()
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("preview directory not removed: %v", err)
		}
	}
}

func TestSentAttachmentPairedProjectWorkCannotOpenHostPath(t *testing.T) {
	a := &app{}
	c := newChat()
	c.host, c.workRun = "host", "work"
	item := runtime.AttachmentItem{Name: "project.png", MIME: "image/png", Size: 8, Path: "/host/copy"}
	turn := savedTurn(1, runtime.TurnItem{RunID: "run", Attachments: []runtime.AttachmentItem{item}})
	view := ui.NewTester(func() {
		a.sentAttachmentTiles(c, turn, func(string, []byte) error { t.Error("previewed remote project work"); return nil })
	}, 400, 160)
	if !view.HasText("Image · No preview on this Mac") {
		t.Fatalf("unsupported copy not explained: %v", view.Texts())
	}
	if _, _, err := a.readSentFile(context.Background(), link{host: c.host, workRun: c.workRun}, "run", sentFile{item: item, saved: true}); !errors.Is(err, errSentUnavailable) {
		t.Fatalf("paired project path was not refused: %v", err)
	}
}

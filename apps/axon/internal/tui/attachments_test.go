package tui

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
)

func img(name string) core.Image { return core.Image{Name: name, Data: []byte("x")} }

func typeText(e *Editor, s string) {
	for _, r := range s {
		e.Handle(Key{Rune: r})
	}
}

func TestBackspaceDeletesInlineAttachments(t *testing.T) {
	e := NewEditor(nil)
	_ = e.AddAttachment(img("a"))
	_ = e.AddAttachment(img("b"))
	e.Handle(Key{Name: "backspace"})
	if got := e.Attachments(); len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("after one backspace: %+v, want only a", got)
	}
	e.Handle(Key{Name: "backspace"})
	e.Handle(Key{Name: "backspace"})
	if e.HasAttachments() || e.Text() != "" {
		t.Errorf("attachments %v, text %q, want none", e.HasAttachments(), e.Text())
	}
}

func TestBackspaceInTextKeepsAttachments(t *testing.T) {
	e := NewEditor(nil)
	_ = e.AddAttachment(img("a"))
	typeText(e, "hi")
	e.Handle(Key{Name: "backspace"})
	if e.Text() != "[Image #1]h" || !e.HasAttachments() {
		t.Errorf("text %q, attached %v, want h and the image kept", e.Text(), e.HasAttachments())
	}
	e.Handle(Key{Name: "home"})
	e.Handle(Key{Name: "backspace"})
	if !e.HasAttachments() || e.Text() != "[Image #1]h" {
		t.Errorf("backspace at zero changed text/attachment: %q, %v", e.Text(), e.HasAttachments())
	}
	e.Handle(Key{Name: "delete"})
	if e.HasAttachments() || e.Text() != "h" {
		t.Errorf("delete did not remove marker atomically: %q, %v", e.Text(), e.HasAttachments())
	}
}

func TestSubmitWithAttachmentsOnly(t *testing.T) {
	e := NewEditor(nil)
	if _, ok := e.Handle(Key{Name: "enter"}); ok {
		t.Fatal("an empty editor submitted")
	}
	_ = e.AddAttachment(img("a"))
	text, ok := e.Handle(Key{Name: "enter"})
	if !ok || text != "[Image #1]" {
		t.Fatalf("Handle(enter) = %q, %v, want marker submission", text, ok)
	}
	if got := e.TakeAttachments(); len(got) != 1 {
		t.Errorf("TakeAttachments = %d images, want 1", len(got))
	}
	if e.HasAttachments() {
		t.Error("the images are still attached after TakeAttachments")
	}
}

func TestAttachmentLimit(t *testing.T) {
	e := NewEditor(nil)
	for i := 0; i < attach.MaxCount; i++ {
		if err := e.AddAttachment(img("a")); err != nil {
			t.Fatalf("image %d: %v", i+1, err)
		}
	}
	if err := e.AddAttachment(img("a")); err != ErrTooManyImages {
		t.Errorf("the ninth image: %v, want ErrTooManyImages", err)
	}
}

func TestHistoryRecallsTextOnly(t *testing.T) {
	h := LoadHistory("")
	e := NewEditor(h)
	typeText(e, "hello")
	_ = e.AddAttachment(img("a"))
	e.Handle(Key{Name: "enter"})
	e.TakeAttachments()
	e.Handle(Key{Name: "up"})
	if e.Text() != "hello" || e.HasAttachments() {
		t.Errorf("recalled %q with images %v, want the text alone", e.Text(), e.HasAttachments())
	}
}

func TestRenderBoxShowsInlineMarker(t *testing.T) {
	e := NewEditor(nil)
	typeText(e, "hi")
	_ = e.AddAttachment(core.Image{Name: "shot.png", Width: 3, Height: 2, Data: make([]byte, 2048)})
	lines, row, _ := e.RenderBox(60, 1)
	chip := -1
	for i, l := range lines {
		if strings.Contains(l, "hi[Image #1]") {
			chip = i
		}
	}
	if chip != 1 || len(lines) != 3 || row != 1 {
		t.Errorf("chip row %d, cursor row %d in %q", chip, row, lines)
	}
}

func TestUserBlockChips(t *testing.T) {
	chips := []string{"[Image #1]"}
	lines := UserBlockChips("hello", chips, 40, "")
	if len(lines) != 1 || !strings.Contains(lines[0], "hello [Image #1]") || strings.Contains(lines[0], StyleAccent) {
		t.Errorf("lines = %q, want text and marker inline in the normal foreground", lines)
	}
	inline := UserBlockChips("before [Image #1] after", chips, 40, "")
	if len(inline) != 1 || !strings.Contains(inline[0], "before [Image #1] after") || strings.Count(inline[0], "[Image #1]") != 1 {
		t.Errorf("inline position lost or marker duplicated: %q", inline)
	}
	only := UserBlockChips("", chips, 40, "")
	if len(only) != 1 || !strings.Contains(only[0], "[Image #1]") {
		t.Errorf("attachments only: %q", only)
	}
	if got, want := UserBlockChips("hello", nil, 40, ""), UserBlock("hello", 40, ""); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("without chips the block differs from UserBlock")
	}
}

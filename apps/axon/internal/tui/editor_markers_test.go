package tui

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestMarkerCursorInsertionAndIdentity(t *testing.T) {
	e := NewEditor(nil)
	e.SetTextAt("before after", 7)
	if err := e.AddAttachment(img("a")); err != nil {
		t.Fatal(err)
	}
	if e.Text() != "before [Image #1]after" || e.Cursor() != 17 {
		t.Fatalf("text %q cursor %d", e.Text(), e.Cursor())
	}
	e.Handle(Key{Name: "left"})
	if e.Cursor() != 7 {
		t.Fatalf("left landed at %d", e.Cursor())
	}
	e.Handle(Key{Name: "right"})
	if e.Cursor() != 17 {
		t.Fatalf("right landed at %d", e.Cursor())
	}
	e.Handle(Key{Name: "home"})
	typeText(e, "prefix ")
	e.Handle(Key{Name: "end"})
	for range "after" {
		e.Handle(Key{Name: "backspace"})
	}
	e.Handle(Key{Name: "backspace"})
	if e.Text() != "prefix before " || e.HasAttachments() {
		t.Fatalf("delete after prefix edit: %q, %v", e.Text(), e.HasAttachments())
	}
	typeText(e, "[Image #1]")
	if e.HasAttachments() {
		t.Fatal("typed marker attached an image")
	}
	e.Handle(Key{Name: "backspace"})
	if !strings.HasSuffix(e.Text(), "[Image #1") {
		t.Fatalf("literal was atomic: %q", e.Text())
	}
}

func TestMarkerDeletionCommands(t *testing.T) {
	for _, key := range []Key{{Name: "backspace"}, {Name: "ctrl+w"}, {Name: "backspace", Alt: true}, {Name: "ctrl+u"}} {
		e := NewEditor(nil)
		_ = e.AddAttachment(img("a"))
		e.Handle(key)
		if e.Text() != "" || e.HasAttachments() {
			t.Errorf("%+v: %q, %v", key, e.Text(), e.HasAttachments())
		}
	}
	for _, key := range []Key{{Name: "delete"}, {Name: "ctrl+d"}, {Rune: 'd', Alt: true}, {Name: "ctrl+k"}} {
		e := NewEditor(nil)
		_ = e.AddAttachment(img("a"))
		e.Handle(Key{Name: "home"})
		e.Handle(key)
		if e.Text() != "" || e.HasAttachments() {
			t.Errorf("%+v: %q, %v", key, e.Text(), e.HasAttachments())
		}
	}
}

func TestMultipleMarkersRenumberAndClear(t *testing.T) {
	e := NewEditor(nil)
	typeText(e, "left right")
	_ = e.AddAttachment(img("a"))
	e.Handle(Key{Name: "home"})
	_ = e.AddAttachment(img("b"))
	if e.Text() != "[Image #2]left right[Image #1]" {
		t.Fatal(e.Text())
	}
	e.Handle(Key{Name: "end"})
	e.Handle(Key{Name: "backspace"})
	if e.Text() != "[Image #1]left right" || len(e.Attachments()) != 1 || e.Attachments()[0].Name != "b" {
		t.Fatalf("%q, %+v", e.Text(), e.Attachments())
	}
	e.ClearAttachments()
	if e.Text() != "left right" || e.HasAttachments() || e.Cursor() != len(e.Text()) {
		t.Fatalf("clear: %q, %d", e.Text(), e.Cursor())
	}
}

func TestSetTextRetainsOnlyExistingMarkers(t *testing.T) {
	e := NewEditor(nil)
	e.SetText("hello ")
	_ = e.AddAttachment(img("a"))
	e.SetTextAt("new hello [Image #1] ending", 22)
	if !e.HasAttachments() || e.markers[0].start != 10 {
		t.Fatalf("external edit lost attachment: %+v", e.markers)
	}
	e.SetText("new hello ending")
	if e.HasAttachments() {
		t.Fatal("removed marker retained attachment")
	}
	e.SetText("[Image #1]")
	if e.HasAttachments() {
		t.Fatal("SetText attached a literal")
	}
}

func TestSetTextDoesNotStealLiteralIdentity(t *testing.T) {
	e := NewEditor(nil)
	typeText(e, "[Image #1] ")
	_ = e.AddAttachment(img("a"))
	e.SetText("[Image #1] [Image #1] tail")
	e.Handle(Key{Name: "home"})
	e.Handle(Key{Name: "delete"})
	if !e.HasAttachments() {
		t.Fatal("literal stole the real marker identity")
	}
}

func TestMarkerHistoryDraftAndSubmission(t *testing.T) {
	h := LoadHistory("")
	h.Add("older")
	e := NewEditor(h)
	typeText(e, "literal [Image #1] actual ")
	_ = e.AddAttachment(img("a"))
	e.Handle(Key{Name: "home"})
	e.Handle(Key{Name: "up"})
	if e.HasAttachments() || e.Text() != "older" {
		t.Fatalf("history: %q %+v", e.Text(), e.Attachments())
	}
	e.Handle(Key{Name: "down"})
	if !e.HasAttachments() || e.Text() != "literal [Image #1] actual [Image #1]" {
		t.Fatalf("draft: %q", e.Text())
	}
	text, ok := e.Handle(Key{Name: "enter"})
	if !ok || text != "literal [Image #1] actual [Image #1]" || !e.HasAttachments() || e.Text() != "" {
		t.Fatalf("submission %q %v %+v", text, ok, e.Attachments())
	}
	e.SetText("")
	if len(e.TakeAttachments()) != 1 {
		t.Fatal("submission lost images before TakeAttachments")
	}
	e.Handle(Key{Name: "up"})
	if e.Text() != "literal [Image #1] actual " || e.HasAttachments() {
		t.Fatalf("history retained actual marker: %q", e.Text())
	}
}

func TestClearAttachmentsAlsoClearsHistoryDraftImages(t *testing.T) {
	h := LoadHistory("")
	h.Add("older")
	e := NewEditor(h)
	typeText(e, "draft ")
	_ = e.AddAttachment(img("a"))
	e.Handle(Key{Name: "home"})
	e.Handle(Key{Name: "up"})
	e.ClearAttachments()
	e.Handle(Key{Name: "down"})
	if e.HasAttachments() || e.Text() != "draft " {
		t.Fatalf("cleared draft restored images: %q, %+v", e.Text(), e.Attachments())
	}
}

func TestRestoreAttachmentMarkers(t *testing.T) {
	for _, text := range []string{"before [Image #1] after", "legacy"} {
		e := NewEditor(nil)
		e.RestoreAttachments(text, []core.Image{img("a"), img("b")})
		if len(e.Attachments()) != 2 || strings.Count(e.Text(), "[Image #1]") != 1 || strings.Count(e.Text(), "[Image #2]") != 1 {
			t.Fatalf("restore: %q, %+v", e.Text(), e.Attachments())
		}
		e.Handle(Key{Name: "backspace"})
		if len(e.Attachments()) != 1 {
			t.Fatal("restored marker not atomic")
		}
	}
}

func TestMarkerRenderAndClickWrapping(t *testing.T) {
	e := NewEditor(nil)
	e.SetText("abc")
	_ = e.AddAttachment(img("a"))
	e.SetText(e.Text() + "tail")
	lines, _, _ := e.RenderBox(13, 1) // seven text cells: the marker spans rows.
	if len(lines) < 4 {
		t.Fatalf("not wrapped: %q", lines)
	}
	// Click each drawn byte, including the marker's continuation on row two.
	for off := 0; off < len(e.Text()); off++ {
		row, col := off/7+1, off%7+boxLeadCols(13)
		if !e.ClickBox(13, row, col) {
			t.Fatal("click rejected")
		}
		want := off
		if off > 3 && off < 13 {
			want = 3
		}
		if e.Cursor() != want {
			t.Fatalf("click byte %d: cursor %d, want %d", off, e.Cursor(), want)
		}
	}
	e.ClickBox(13, 2, boxLeadCols(13)+1)
	e.Handle(Key{Name: "delete"})
	if e.Text() != "abctail" || e.HasAttachments() {
		t.Fatalf("click/delete: %q", e.Text())
	}
}

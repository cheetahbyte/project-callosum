package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestRemoteSteeringRestoresRejectedImageDraft(t *testing.T) {
	a := attachUI{editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), width: 80, opID: "op1"}
	a.editor.SetText("remote draft ")
	if err := a.editor.AddAttachment(core.Image{Name: "waiting.png", Data: []byte{1, 2, 3}}); err != nil {
		t.Fatal(err)
	}
	text, ok := a.editor.Handle(tui.Key{Name: "enter"})
	if !ok {
		t.Fatal("editor did not submit the image draft")
	}
	a.submit(text, modeSteer)
	if got := a.editor.Attachments(); a.editor.Text() != text || len(got) != 1 || got[0].Name != "waiting.png" {
		t.Fatalf("rejected draft = %q %+v", a.editor.Text(), got)
	}
}

func TestQueueDraftRetainsAttachmentsThatDoNotFitUntilAltUp(t *testing.T) {
	a := attachUI{editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80, term: &tui.Terminal{}}
	for range attach.MaxCount {
		if err := a.editor.AddAttachment(core.Image{Name: "current.png"}); err != nil {
			t.Fatal(err)
		}
	}
	a.restoreQueueDraft([]core.QueuedMessage{{Display: "recovered", DisplayImages: []core.Image{{Name: "recovered.png"}}}})
	if got := a.editor.Attachments(); len(got) != attach.MaxCount || got[0].Name != "current.png" {
		t.Fatalf("existing attachments changed: %+v", got)
	}
	a.editor.ClearAttachments()
	a.key(tui.Key{Name: "up", Alt: true})
	if got := a.editor.Attachments(); len(got) != 1 || got[0].Name != "recovered.png" || !strings.Contains(a.editor.Text(), "recovered") {
		t.Fatalf("Alt+Up did not recover the overflow draft: %q %+v", a.editor.Text(), got)
	}
}

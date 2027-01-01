package main

import (
	"strings"
	"testing"
)

func TestHostedBtwShowsTheAnswerWithoutChangingTheEditor(t *testing.T) {
	a, h := btwUI(t)
	a.running = true
	a.editor.SetText("draft prompt")
	before := a.screen.NextSeq()
	a.hostedBtw("  how does this work?  ")
	h.asked("how does this work?").answer("From the **snapshot**.", nil)
	nextRPCResult(t, a).fn()
	panel := plainText(a.hostedBtwPanel().RenderMenu(60, 10))
	if !strings.Contains(panel, "From the snapshot.") || strings.Contains(panel, "Waiting") {
		t.Fatalf("answered panel = %q", panel)
	}
	if a.editor.Text() != "draft prompt" || !a.running || a.screen.NextSeq() != before {
		t.Fatal("aside disturbed the editor, active run, or transcript")
	}
}

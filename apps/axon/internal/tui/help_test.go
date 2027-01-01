package tui

import (
	"strings"
	"testing"
)

func TestHelpPanelListsKeysAndFits(t *testing.T) {
	h := NewHelp([]HelpRow{{"enter", "send"}, {"ctrl+f", "search"}, {"?", "this list"}})
	rows := h.RenderMenu(60, 10)
	if len(rows) != 4 {
		t.Fatalf("title and three rows, got %q", plainAll(rows))
	}
	got := plainAll(rows)
	if !strings.Contains(got[0], "Shortcuts") || !strings.Contains(got[0], "any key closes") {
		t.Errorf("title %q", got[0])
	}
	if !strings.Contains(got[1], "enter") || !strings.Contains(got[1], "send") || strings.Contains(rows[1], wantSelect) {
		t.Errorf("rows list a key and what it does, with no selection: %q", rows[1])
	}
	if cut := h.RenderMenu(60, 3); len(cut) != 3 {
		t.Errorf("room for three rows: %d", len(cut))
	}
	if h.RenderMenu(60, 0) != nil {
		t.Error("no room, no rows")
	}
	for w := 1; w <= 200; w++ {
		for _, r := range h.RenderMenu(w, 10) {
			if displayWidth(r) > w {
				t.Fatalf("width %d: row of %d cells %q", w, displayWidth(r), r)
			}
		}
	}
}

func TestPanelAttachFramesPanelAndSeparatesBox(t *testing.T) {
	l := newPanelLayout(30)
	panel, sep, ok := l.attach([]string{l.row("x", false, "")}, "")
	if !ok || len(panel) != 2 || plain(panel[0]) != "╭────────────────────────────╮" || plain(sep) != "├────────────────────────────┤" {
		t.Errorf("panel %q separator %q ok %v", plainAll(panel), plain(sep), ok)
	}
	if _, _, ok := l.attach(nil, ""); ok {
		t.Error("an empty panel has no frame")
	}
	narrow := newPanelLayout(boxMinWidth - 1)
	rows, _, ok := narrow.attach([]string{narrow.row("x", false, "")}, "")
	if ok || len(rows) != 1 || strings.Contains(rows[0], "│") {
		t.Errorf("a panel too narrow for the frame has none: %q", rows)
	}
}

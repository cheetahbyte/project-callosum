package tui

import (
	"fmt"
	"strings"
)

// ResultView is a scrollable text panel. It holds the text only while it is open.
type ResultView struct {
	title     string
	render    func(width int) []string
	edgeTitle bool
	top       int
	shown     int // text rows of the last render, for paging
	wrapped   []string
	wrapW     int
}

// NewResultView returns a panel titled title that shows text.
func NewResultView(title, text string) *ResultView {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		text = "(No output)"
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = escapeAll(strings.ReplaceAll(l, "\t", "    "))
	}
	return &ResultView{title: title, shown: 1, render: func(width int) (rows []string) {
		for _, l := range lines {
			rows = append(rows, wrapLine(l, width)...)
		}
		return rows
	}}
}

// NewTextPanel shows styled rows supplied at the panel's content width.
// The result is cached until the width changes, and the title is in the frame.
func NewTextPanel(title string, render func(width int) []string) *ResultView {
	return &ResultView{title: title, render: render, edgeTitle: true, shown: 1}
}

// PanelTitle returns the frame title, or an empty string if the title is drawn in the body.
func (v *ResultView) PanelTitle(int) string {
	if !v.edgeTitle {
		return ""
	}
	return styleBold + escapeAll(v.title) + styleBoldOff
}

// Scroll moves the view n rows down, or up for a negative n.
func (v *ResultView) Scroll(n int) { v.top = max(0, v.top+n) }

// Page moves the view n pages down, or up for a negative n.
func (v *ResultView) Page(n int) { v.Scroll(n * max(1, v.shown-1)) }

// Home and End move to the first or the last row.
func (v *ResultView) Home() { v.top = 0 }

// End scrolls to the end of the result.
func (v *ResultView) End() { v.top = 1 << 30 }

func (v *ResultView) rowsAt(width int) []string {
	if v.wrapW != width {
		v.wrapped = v.render(width)
		v.wrapW = width
	}
	return v.wrapped
}

// RenderMenu draws the title row and a window of the text, wrapped to the
// panel, in as many rows as maxRows leaves.
func (v *ResultView) RenderMenu(width, maxRows int) []string {
	if maxRows < 1 {
		return nil
	}
	l := newPanelLayout(width)
	rows := v.rowsAt(max(1, l.content))
	if !v.edgeTitle {
		maxRows--
	}
	vis := min(len(rows), maxRows)
	v.top = max(0, min(v.top, len(rows)-vis))
	v.shown = max(1, vis)
	var out []string
	if !v.edgeTitle {
		note := "esc closes"
		if vis < len(rows) {
			note = fmt.Sprintf("%d–%d of %d · ↑↓ pgup pgdn · esc closes", v.top+1, v.top+vis, len(rows))
		}
		out = append(out, l.title(v.title, note))
	}
	for i, r := range rows[v.top : v.top+vis] {
		arrow := ""
		switch {
		case i == vis-1 && v.top+vis < len(rows):
			arrow = "↓"
		case i == 0 && v.top > 0:
			arrow = "↑"
		}
		out = append(out, l.row(truncate(r, l.content), false, arrow))
	}
	return out
}

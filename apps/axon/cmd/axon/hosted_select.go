package main

import (
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

// hostedSelection handles selection before attach key dispatch. A stationary
// single click falls through on release so attach can open the link as usual.
func (a *attachUI) hostedSelection(k tui.Key, last *pressStamp) bool { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if k.Click == nil {
		if strings.HasPrefix(k.Name, "wheel") {
			return false
		}
		a.press, *last = nil, pressStamp{}
		if a.screen.SelClear() && k.Name == "esc" {
			a.attachHint = ""
			a.drawPrompt()
			return true
		}
		return false
	}

	c := *k.Click
	switch {
	case c.Hover:
	case c.Release:
		if p := a.press; p != nil {
			text, selected := a.screen.SelRelease(c.Col, c.Row)
			if !selected && !p.Drag && last.count == 1 && p.Col == c.Col && p.Row == c.Row {
				return false
			}
			a.press = nil
			if text != "" {
				a.term.CopyToClipboard(text)
				copyWithHelper(text)
				a.attachHint = "copied " + plural(strings.Count(text, "\n")+1, "line", "lines")
				a.drawPrompt()
			}
		}
	case c.Drag:
		if a.press != nil {
			a.press.Drag = true
			a.screen.SelDrag(c.Col, c.Row)
		}
	default:
		now := time.Now()
		count := 1
		if last.count > 0 && last.col == c.Col && last.row == c.Row && now.Sub(last.at) < multiClickGap {
			count = last.count%3 + 1
		}
		*last = pressStamp{col: c.Col, row: c.Row, count: count, at: now}
		a.press = &c
		a.screen.SelBegin(c.Col, c.Row, count)
		if a.picker == nil && a.choice == nil && a.tasks == nil && a.agentPanel == nil {
			row, col, ok := a.screen.BoxCell(c.Col, c.Row)
			if ok && a.editor.ClickBox(a.boxWidth(), row, col) {
				a.updateCommands(tui.Key{})
				a.drawPrompt()
			}
		}
	}
	return true
}

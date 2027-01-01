package main

import (
	"slices"

	"github.com/cheetahbyte/axon/internal/tui"
)

// bootTyping reports whether k only edits the text of the prompt, the same
// way before the session is open as after: characters other than a '?' that
// would open the key overview at an empty prompt, Backspace, Delete, and
// moving the cursor along the line.
func bootTyping(k tui.Key, empty bool) bool {
	if k.Click != nil || k.Focus || k.Background != nil || k.Theme != 0 || k.Paste != "" || k.Alt {
		return false
	}
	if k.Name == "" {
		return k.Rune != 0 && (k.Rune != '?' || !empty)
	}
	switch k.Name {
	case "backspace", "delete", "left", "right":
		return true
	}
	return false
}

func (a *attachUI) bootFrame(status, cwd string) func() {
	local := cwd != ""
	if local && slices.Contains(a.segments, "git") {
		a.git = gitBranch(cwd)
	}
	return func() {
		start := a.screen.Start()
		if start {
			a.screen.SetStart(a.startHeader())
		}
		lines, row, col := a.editor.RenderBox(a.boxWidth(), 1)
		a.screen.SetPrompt(lines, row, col)
		left := modelText(a.target.model, nil)
		hint := a.idleHint(left)
		if a.target.cancellable {
			hint = tui.StyleDim + "esc cancel" + tui.StyleDimOff
		}
		a.screen.SetHint(left, hint)
		segs := []tui.Segment{{Name: "connecting", Text: status, Left: true}}
		if local && start {
			segs = []tui.Segment{{Name: "cwd", Text: cleanLine(tildePath(cwd)), Left: true, Path: true}}
			if a.git != "" {
				g := tui.Segment{Name: "git", Text: a.git, Left: true}
				if a.nerd {
					g.Icon = iconGit
				}
				segs = append(segs, g)
			}
		}
		_, w := tui.StatusSpan(a.width, start)
		a.screen.SetStatus(tui.StatusLine(segs, w))
	}
}

// replayBootKey hands the oldest key held while the session opened to the
// key handler and reports whether one was taken. Once the user quits, the
// held keys are dropped unhandled. One key per call lets the loop paint and
// switch sessions between them, so keys after a switch wait for the new one.
func (a *attachUI) replayBootKey() bool {
	if len(a.bootKeys) == 0 {
		return false
	}
	if a.quitting {
		a.bootKeys = nil
		return true
	}
	k := a.bootKeys[0]
	a.bootKeys = a.bootKeys[1:]
	a.key(k)
	return true
}

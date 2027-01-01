package main

import (
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

const (
	fileTimeout = 5 * time.Second
)

type fileResult struct {
	seq   int
	paths []string
	err   error
}

// menuState is the editor text and cursor at which the user closed the menu
// with Esc; the menu stays closed until either changes.
type menuState struct {
	text string
	cur  int
	on   bool
}

// menuHint is the key hint of the open menu, run being whether Enter runs
// the selected entry.
func menuHint(run bool) string {
	if run {
		return "tab complete · enter run · esc close"
	}
	return "tab complete · esc close"
}

// enterRuns reports whether Enter runs the selected entry rather than doing
// what Tab does: in the first word, an entry without arguments or a built-in
// command whose arguments are optional, such as /tasks.
func enterRuns(first bool, it tui.Item) bool {
	if !first || it.Note {
		return false
	}
	return !it.Args || it.Optional
}

func (a *attachUI) updateCommands(k tui.Key) {
	a.menu = nil
	text, cur := a.editor.Text(), a.editor.Cursor()
	if shut := a.hostedFiles.shut; shut.on && (shut.text != text || shut.cur != cur) {
		a.hostedFiles.shut = menuState{}
	}
	if k.Name == "up" || k.Name == "down" {
		a.resetHostedFiles()
		return
	}
	if tok, ok := a.hostedFileToken(); ok {
		a.updateHostedFiles(tok)
		return
	}
	a.resetHostedFiles()
	if a.cdArgument(text, cur) {
		return
	}
	tok, ok := tui.FindCompleteToken(text, cur)
	if !ok {
		return
	}
	m := tui.NewMenu(a.completionItems(tok.First))
	m.SetFilter(tok.Typed)
	if _, ok := m.Selected(); ok {
		a.menu, a.menuTok = m, tok
	}
}

// commandKey applies k to the open menu and reports whether it was used.
func (a *attachUI) commandKey(k tui.Key) bool { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	f := &a.hostedFiles
	if f.source != nil {
		if tok, ok := a.hostedFileToken(); !ok || tok != a.menuTok || f.dir != a.state.Cwd {
			a.resetHostedFiles()
		} else if k.Name == "esc" && (a.menu != nil || f.cancel != nil) {
			a.dismissHostedFiles()
			return true
		}
	}
	if a.menu == nil {
		return false
	}
	switch {
	case k.Name == "up" || k.Name == "ctrl+p":
		a.menu.Move(-1)
	case k.Name == "down" || k.Name == "ctrl+n":
		a.menu.Move(1)
	case k.Name == "esc":
		a.menu = nil
	case k.Name == "tab" || k.Name == "enter" && !k.Alt:
		it, ok := a.menu.Selected()
		a.menu = nil
		if !ok || it.Note {
			if it.Note {
				a.dismissHostedFiles()
			}
			return true
		}
		text, cur := tui.ApplyCompletion(a.editor.Text(), a.menuTok, it.Value, it.Args)
		a.editor.SetTextAt(text, cur)
		a.resetHostedFiles()
		if k.Name == "enter" && enterRuns(a.menuTok.First, it) {
			if text, ok := a.editor.Handle(k); ok {
				a.submit(text, submitModeFor(a.running || a.sending, k))
			}
		}
	default:
		return false
	}
	return true
}

// cdArgument reports whether the cursor is past the name of an enabled /cd.
func (a *attachUI) cdArgument(text string, cur int) bool {
	if cur <= len("/cd") || !strings.HasPrefix(text, "/cd") || strings.IndexAny(text, " \t\n") != len("/cd") {
		return false
	}
	return offers[directoryControls](a.client)
}

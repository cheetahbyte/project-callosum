package main

import (
	"errors"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/tui"
)

const (
	fileTimeout = 5 * time.Second
	noDirSearch = "directory suggestions need fsearch; see the search setting"
)

var errNoDirSearch = errors.New(noDirSearch)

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

// updateCommands opens, updates, or closes the completion menu after key k
// went to the editor: the commands for a /name token, and in a local session
// the directories for the argument of /cd and the files and agents for an @
// token. A history move leaves it closed, so that Up and Down keep walking
// the history.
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
	if tok, cd, ok := a.hostedFileToken(); ok {
		a.updateHostedFiles(tok, cd)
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
		if tok, cd, ok := a.hostedFileToken(); !ok || cd != f.cd || tok != a.menuTok || f.dir != a.state.Cwd {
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
	c, _ := findCommand("cd")
	return a.commandEnabled(c)
}

func dirItem(path string) tui.Item {
	return tui.Item{Label: path + "/", Value: path}
}

// agentItems are the menu entries of the subagents in defs whose mention
// holds typed, the text after the @.
func agentItems(defs []agentdef.Definition, typed string) []tui.Item {
	typed = strings.ToLower(typed)
	var items []tui.Item
	for _, d := range defs {
		mention := agentdef.MentionPrefix + d.Name
		if !strings.Contains(strings.ToLower(mention[1:]), typed) {
			continue
		}
		items = append(items, tui.Item{Label: cleanLine(d.Name) + " (agent)", Detail: cleanLine(d.Description), Value: mention, Args: true})
	}
	return items
}

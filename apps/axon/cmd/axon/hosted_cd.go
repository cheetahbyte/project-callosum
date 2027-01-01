package main

import (
	"errors"
	"strings"

	"github.com/cheetahbyte/axon/internal/tui"
)

var errSwitchCancelled = errors.New("the directory change was cancelled")

type switchError struct {
	err  error
	text string
	keys []tui.Key
}

func (e *switchError) Error() string { return e.err.Error() }
func (e *switchError) Unwrap() error { return e.err }

func (a *attachUI) hostedCD(args string) {
	dirs, ok := capability[directoryControls](a, "/cd")
	if !ok || a.refuseBusy("/cd") {
		return
	}
	switch {
	case a.modelChanging:
		a.notice(tui.StyleDim, "Wait for the model or thinking level to change before /cd.")
		return
	case len(a.localNext)+len(a.queueDraft) > 0:
		a.notice(tui.StyleWarn, "Messages for this directory are still unsent. Press Alt+Up to take them back, then send or clear them before /cd.")
		return
	}
	path := args
	if path == "" {
		path = a.homeDir()
	}
	dir, err := dirs.Directory(path)
	switch {
	case err != nil:
		a.notice(tui.StyleError, "Cannot change the directory: "+err.Error())
	case dir == a.state.Cwd:
		a.notice(tui.StyleDim, "Already in "+tildePath(dir)+".")
	default:
		a.switchTo = &hostedSwitch{dir: dir}
	}
}

func (a *attachUI) homeDir() string {
	if a.target.home != "" {
		return a.target.home
	}
	return a.target.dir
}

func (a *attachUI) switchFailed(err error) error {
	return &switchError{err: err, text: a.editor.Text(), keys: a.bootKeys}
}

func (a *attachUI) recoverSwitch(err error, width int) {
	held := a.bootKeys
	a.bootKeys = nil
	var failed *switchError
	if errors.As(err, &failed) {
		if failed.text != "" {
			held = append(held, tui.Key{Paste: failed.text})
		}
		held = append(held, failed.keys...)
	}
	for _, k := range held {
		switch {
		case k.Name == "enter":
			a.editor.Handle(tui.Key{Name: "ctrl+j"})
		case k.Paste != "" || bootTyping(k, a.editor.Text() == ""):
			a.editor.Handle(k)
		}
	}
	if now := a.term.Width(); now != width {
		a.width = now
		a.md.SetWidth(a.mdWidth())
		a.screen.DropHistoryPages()
	}
	a.screen.Invalidate()
	if errors.Is(err, errSwitchCancelled) {
		a.notice(tui.StyleDim, "Cancelled. Still in "+tildePath(a.state.Cwd)+".")
		return
	}
	a.notice(tui.StyleError, err.Error())
}

func (a *attachUI) resumeCommand(id string) string {
	command := "axon --resume " + id
	if dir := a.target.dir; dir != a.homeDir() {
		command = "cd '" + strings.ReplaceAll(cleanLine(dir), "'", `'\''`) + "' && " + command
	}
	return command
}

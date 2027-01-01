package main

import (
	"os"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) sessionDir() string {
	if a.state.SessionCwd != "" {
		return a.state.SessionCwd
	}
	return a.state.Cwd
}

// hostedSwitch opens session id, or a new one; rejoin reconnects to the
// runtime this process hosts.
type hostedSwitch struct {
	id, prompt string
	rejoin     bool
}

// Keep the current attachment until the replacement has completed hello.
func (a *attachUI) switchSession(keys <-chan tui.Key, sigs <-chan os.Signal) bool {
	target := a.switchTo
	a.switchTo = nil
	opts := sessionTarget{dir: a.sessionDir(), resume: target.id, direct: a.target.direct, separate: a.target.separate}
	// Work that starts after this check is not lost: runTerminal releases the
	// old runtime, which ends only once it has no work and no client.
	if target.rejoin {
		opts.owned = a.owned
	} else if a.refuseBusy("switching sessions") {
		return false
	}
	if target.id == "" {
		opts.model, opts.effort = a.state.Model, a.state.Thinking
	}
	if target.prompt != "" {
		opts.dir = a.state.Cwd
	}
	next, err := openTerminalSession(a.term, keys, sigs, opts, a.localSettings, a.openSession)
	if target.rejoin && (err != nil || next == nil) {
		// The old client is gone; leave, and keep whatever still runs.
		a.quitting = true
		if err != nil {
			a.detachedMsg = "cannot reconnect to the session: " + err.Error()
		}
		return false
	}
	if err != nil {
		a.screen.Invalidate()
		a.notice(tui.StyleError, err.Error())
		return false
	}
	if next != nil {
		next.continued = a.continued
		next.detaching = target.rejoin && a.detaching
		next.bootKeys = append(a.bootKeys, next.bootKeys...)
		if target.prompt != "" {
			next.submit(target.prompt, modeSend)
		}
	}
	a.nextUI = next
	return true
}

type resumeSummary struct {
	ID, FirstUser string
	Modified      time.Time
}

// resumeCatalog lists the saved sessions of a directory.
type resumeCatalog interface {
	Sessions(dir string) ([]resumeSummary, error)
	Saved(dir, id string) bool
}

func (a *attachUI) hostedResume() {
	catalog, ok := capability[resumeCatalog](a, "/resume")
	if !ok {
		return
	}
	infos, err := catalog.Sessions(a.sessionDir())
	if err != nil {
		a.notice(tui.StyleError, err.Error())
		return
	}
	items := resumeItems(infos, a.state.SessionID, time.Now())
	if len(items) == 0 {
		a.notice(tui.StyleDim, "No other session in this directory.")
		return
	}
	a.picker = tui.NewPicker("Resume session", items)
	a.picker.SetPlaceholder("Filter sessions…")
	a.pick = func(it tui.Item) {
		a.switchTo = &hostedSwitch{id: it.Value}
	}
}

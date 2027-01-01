package main

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) sessionDir() string {
	if a.state.SessionCwd != "" {
		return a.state.SessionCwd
	}
	return a.state.Cwd
}

type hostedSwitch struct {
	id, dir string
	handoff *terminalapi.HandoffResult
}

// Keep the current attachment until the replacement has completed hello.
func (a *attachUI) switchSession(keys <-chan tui.Key, sigs <-chan os.Signal) bool {
	target := a.switchTo
	a.switchTo = nil
	if a.refuseBusy("switching sessions") {
		return false
	}
	opts := sessionTarget{dir: a.sessionDir(), resume: target.id, readOnly: a.state.ReadOnly, home: a.homeDir()}
	if target.id == "" {
		opts.effort = a.state.Thinking
		if strings.Contains(a.state.Model, "/") {
			opts.model = a.state.Model
		}
	}
	if target.handoff != nil {
		opts.dir, opts.handoff = a.state.Cwd, target.handoff
	}
	if target.dir != "" {
		opts.dir, opts.cancellable = target.dir, true
	}
	width := a.term.Width()
	next, err := openTerminalSession(a.term, keys, sigs, opts, a.localSettings, a.openSession)
	if err != nil {
		a.recoverSwitch(err, width)
		if target.handoff != nil {
			a.settleFollowUps(false, nil)
		}
		return false
	}
	if next != nil {
		next.continued = a.continued
		next.bootKeys = append(a.bootKeys, next.bootKeys...)
		if target.dir != "" {
			next.notice(tui.StyleDim, "New conversation in "+tildePath(next.state.Cwd)+". Earlier ones stay in their own directories.")
		}
		if target.handoff != nil {
			next.startHandoff(a, target.handoff)
		}
	}
	a.nextUI = next
	return true
}

type resumeSummary struct {
	ID, FirstUser string
	Modified      time.Time
}

type resumeCatalog interface {
	Sessions(ctx context.Context, dir string) ([]resumeSummary, error)
}

func (a *attachUI) hostedResume() {
	catalog, ok := capability[resumeCatalog](a, "/resume")
	if !ok {
		return
	}
	dir := a.sessionDir()
	a.doRPC(func(ctx context.Context) (func(), error) {
		infos, err := catalog.Sessions(ctx, dir)
		if err != nil {
			return nil, err
		}
		return func() { a.openResumePicker(infos) }, nil
	})
}

func (a *attachUI) openResumePicker(infos []resumeSummary) {
	defer a.drawAll()
	if a.picker != nil || a.choice != nil || a.help != nil || a.result != nil || a.menu != nil || a.tasks != nil || a.agentPanel != nil || a.mcpPanel != nil {
		return
	}
	items := resumeItems(infos, a.state.SessionID, time.Now())
	if len(items) == 0 {
		a.notice(tui.StyleDim, "No other conversation in this directory.")
		return
	}
	a.picker = tui.NewPicker("Resume conversation", items)
	a.picker.SetPlaceholder("Filter conversations…")
	a.pick = func(it tui.Item) {
		a.switchTo = &hostedSwitch{id: it.Value}
	}
}

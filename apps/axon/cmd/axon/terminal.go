package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"

	"golang.org/x/term"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

type sessionTarget struct {
	dir, resume, model, effort string
	readOnly                   bool
	home                       string
	cancellable                bool
	handoff                    *terminalapi.HandoffResult
}

func runTerminal(target sessionTarget) int {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "axon: interactive mode needs a terminal; use `callosum` to run a prompt without one")
		return 1
	}
	target.dir = logicalDir(target.dir)
	_, st, err := config.LoadSettings()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigs)
	conts := make(chan os.Signal, 1)
	signal.Notify(conts, syscall.SIGCONT)
	defer signal.Stop(conts)
	t, err := tui.Open(st.Mouse == nil || *st.Mouse)
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	defer t.Close()
	t.SetResumeToken(resumeToken)
	keys := t.Keys()
	a, err := openTerminalSession(t, keys, sigs, target, st, openCallosumSession)
	if err != nil {
		t.Close()
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	for a != nil {
		a.continued = conts
		code := a.runSession(keys, sigs)
		if a.nextUI != nil && a.restartHosted == nil {
			a = a.nextUI
			continue
		}
		t.Close()
		a.printUnsent(os.Stderr)
		if id := a.state.SessionID; id != "" && a.restartHosted == nil {
			fmt.Fprintln(os.Stderr, "Resume with:", a.resumeCommand(id))
		}
		if a.restartHosted != nil {
			return a.restartHosted.exec()
		}
		return code
	}
	return 0
}

func limitClientProcs() {
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(1)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
}

func (a *attachUI) runSession(keys <-chan tui.Key, sigs <-chan os.Signal) int {
	defer a.stopTick()
	defer a.closeSession()
	return a.loop(keys, sigs)
}

func (a *attachUI) closeSession() {
	if a.quitClearsResume() {
		a.term.ClearResume()
	}
	defer a.endSession()
	a.client.Leave()
}

// Switching sessions discards the old client and its pending callbacks only
// after the new session has opened. The terminal keeps its one key reader.
func openTerminalSession(t *tui.Terminal, keys <-chan tui.Key, sigs <-chan os.Signal, target sessionTarget, st config.Settings, open sessionOpener) (*attachUI, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	a := newAttachUI(t, st)
	a.openSession = open
	a.target, a.localSettings = target, st
	if target.resume != "" {
		a.screen.EndStart()
	}
	root := config.Root()
	draw := a.bootFrame("Connecting…", target.dir)
	draw()
	a.screen.Paint()
	history := make(chan *tui.History, 1)
	go func() { history <- tui.LoadHistory(filepath.Join(root, "history.jsonl")) }()
	ready := make(chan openedSession)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		r := open(ctx, target)
		select {
		case ready <- r:
			if r.err == nil {
				return
			}
		case <-ctx.Done():
		}
		r.discard()
	}()
	defer func() {
		if a.client == nil {
			cancel()
		}
	}()
	for {
		select {
		case r := <-ready:
			if r.err != nil {
				return nil, a.switchFailed(r.err)
			}
			a.client, a.state, a.commands = r.client, r.hello.State, r.hello.Commands
			if v := r.hello.State.HostVersion; v != "" {
				a.buildLabel = "v" + v
			}
			limitClientProcs()
			a.endSession = cancel
			text, cur := a.editor.Text(), a.editor.Cursor()
			a.editor = tui.NewEditor(<-history)
			if text != "" {
				a.editor.SetTextAt(text, cur)
			}
			for _, w := range r.hello.Warnings {
				a.notice(tui.StyleWarn, "Warning: "+w)
			}
			a.seedHelloState(a.state)
			a.reportResume(true)
			return a, nil
		case k, ok := <-keys:
			if !ok {
				return nil, nil
			}
			if target.cancellable && (k.Name == "esc" || k.Name == "ctrl+c") {
				return nil, a.switchFailed(errSwitchCancelled)
			}
			if a.bootKey(k) {
				draw()
				a.screen.Paint()
			}
		case <-sigs:
			return nil, nil
		case <-t.Resized():
			a.width = t.Width()
			a.md.SetWidth(a.mdWidth())
			a.screen.Invalidate()
			draw()
			a.screen.Paint()
		}
	}
}

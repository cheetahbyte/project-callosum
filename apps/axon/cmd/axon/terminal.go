package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/term"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/tui"
)

// sessionTarget describes how to reach a runtime. By default the terminal
// joins a live host of the session, or hosts the session in this process on
// its own socket. --direct hosts it without a socket; --separate-host hosts
// it in a detached headless process, which the terminal can leave at once; a
// command target speaks RPC over the command's streams. All targets feed the
// same client loop.
type sessionTarget struct {
	dir, resume, model, effort string
	direct, separate, callosum bool
	command                    []string
	label                      string
	owned                      sessionHost // rejoin this process's runtime
}

func runTerminal(target sessionTarget) int { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	open := sessionOpener(openAxonSession)
	if target.callosum {
		open = openCallosumSession
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "axon: interactive mode needs a terminal; use `axon ask` to run a prompt without one")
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
	a, err := openTerminalSession(t, keys, sigs, target, st, open)
	if err != nil {
		t.Close()
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	// Runtimes of this process that a switch released but that still serve
	// work or other clients. The process exits only after they end.
	var released []sessionHost
	for a != nil {
		a.continued = conts
		code := a.runSession(keys, sigs)
		if a.nextUI != nil && a.restartHosted == nil {
			if a.owned != nil && a.owned != a.nextUI.owned {
				if rt, msg := a.releaseOwned(); rt != nil {
					released = append(released, rt)
					if msg != "" {
						a.nextUI.notice(tui.StyleDim, sentence(msg))
						a.nextUI.drawAll()
					}
				}
			}
			a = a.nextUI
			continue
		}
		t.Close()
		a.printUnsent(os.Stderr)
		if a.detachedMsg != "" {
			fmt.Fprintln(os.Stderr, "axon:", a.detachedMsg)
		}
		if rt, msg := a.releaseOwned(); msg != "" || rt != nil {
			// A restart resumes the session itself; it needs no hint.
			if msg != "" && (a.restartHosted == nil || rt != nil) {
				fmt.Fprintln(os.Stderr, "axon:", msg)
			}
			if rt != nil {
				released = append(released, rt)
			}
		} else if a.target.direct && a.savedID() != "" && a.restartHosted == nil {
			fmt.Fprintln(os.Stderr, "Resume with: axon --direct --resume", a.state.SessionID)
		}
		if a.terminated {
			// SIGTERM ends the process and everything it hosts.
			for _, rt := range released {
				_ = rt.Stop()
			}
		}
		// exec would end the runtimes this process still serves.
		serveReleased(released, sigs, os.Stderr)
		if a.restartHosted != nil {
			return a.restartHosted.exec()
		}
		return code
	}
	return 0
}

// limitClientProcs runs a terminal that only renders a runtime of another
// process on one CPU, which avoids per-CPU allocation caches, and gives a
// process that hosts its runtime all of them.
func limitClientProcs(clientOnly bool) {
	if os.Getenv("GOMAXPROCS") != "" {
		return
	}
	if clientOnly {
		runtime.GOMAXPROCS(1)
	} else {
		runtime.SetDefaultGOMAXPROCS()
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
	a := newAttachUI(t, st, target.label)
	a.openSession = open
	a.target, a.localHost, a.localSettings = target, len(target.command) == 0 && !target.callosum, st
	if target.resume != "" {
		a.screen.EndStart()
	}
	root := config.Root()
	msg := "Starting session…"
	if !a.localHost {
		msg = "Connecting…"
	}
	draw := a.bootFrame(msg, target.dir)
	draw()
	a.screen.Paint()
	history := make(chan *tui.History, 1)
	go func() { history <- tui.LoadHistory(filepath.Join(root, "history.jsonl")) }()
	ready := make(chan openedSession)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		var r openedSession
		if target.owned != nil {
			r = target.owned.Reconnect(ctx)
		} else {
			r = open(ctx, target)
		}
		select {
		case ready <- r:
			if r.err == nil {
				return
			}
		case <-ctx.Done():
		}
		r.discard(target)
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
				return nil, r.err
			}
			a.client, a.owned, a.state, a.commands = r.client, r.owned, r.hello.State, r.hello.Commands
			limitClientProcs(!a.inProcess())
			a.clientID, a.clients = r.hello.ClientID, r.hello.Clients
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
			if id := a.state.SessionID; a.localHost && id != "" {
				_ = config.UpdateState(root, func(s *config.State) {
					if s.LastSession == nil {
						s.LastSession = map[string]string{}
					}
					s.LastSession[a.sessionDir()] = id
				})
				a.reportResume(true)
			}
			return a, nil
		case k, ok := <-keys:
			if !ok {
				return nil, nil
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

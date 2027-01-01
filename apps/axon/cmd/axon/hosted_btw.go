package main

import (
	"context"
	"strings"

	"github.com/cheetahbyte/axon/internal/tui"
)

// hostedAside belongs to one attachment. Only the UI loop mutates it.
type hostedAside struct {
	cancel  context.CancelFunc
	pending bool
	view    *tui.ResultView
}

func (a *attachUI) hostedBtw(args string) {
	question := strings.TrimSpace(args)
	switch {
	case question == "":
		a.notice(tui.StyleError, "Usage: /btw <question>")
		return
	case a.btw != nil && a.btw.pending:
		a.notice(tui.StyleWarn, "A side question is already waiting for its answer. Press Esc to cancel it.")
		return
	}
	asides, ok := capability[asideControls](a, "/btw")
	if !ok {
		return
	}
	a.closeHostedBtw()
	a.menu, a.help, a.result = nil, nil, nil
	a.resultSeq++ // invalidate any pending tool result that would cover the aside
	highlight, mermaid, links := a.mdHighlight, a.mdMermaid, a.mdLinks
	ctx, cancel := context.WithCancel(context.Background())
	side := &hostedAside{cancel: cancel, pending: true, view: asideView(question, nil, highlight, mermaid, links)}
	a.btw = side
	client := a.client
	go func() {
		answer, _, err := asides.Aside(ctx, question)
		result := attachRPCResult{fn: func() {
			if a.btw != side {
				return // cancelled, replaced, or detached
			}
			side.cancel()
			side.pending = false
			side.view = asideView(question, &asideResult{answer, err}, highlight, mermaid, links)
			a.drawPrompt()
		}}
		select {
		case a.rpcResults <- result:
		case <-ctx.Done():
		case <-client.Done():
		}
	}()
}

func (a *attachUI) hostedBtwPanel() tui.Panel {
	if a.btw == nil {
		return nil
	}
	return a.btw.view
}

func (a *attachUI) hostedBtwHint(width int, left string) string {
	if a.btw == nil {
		return ""
	}
	action := "esc close"
	if a.btw.pending {
		action = "esc cancel"
	}
	keys := "↑↓ pgup pgdn · " + action
	if tui.TextWidth(keys) > tui.HintRoom(width, left) {
		return action
	}
	return keys
}

// hostedBtwKey handles the aside without modal capture of the editor. Call
// before transcript scrolling and run interruption; other overlays retain
// their normal key handling.
func (a *attachUI) hostedBtwKey(k tui.Key) bool {
	if a.btw == nil || a.choice != nil || a.picker != nil || a.help != nil || a.result != nil || a.screen.Searching() {
		return false
	}
	if k.Name == "esc" {
		a.menu = nil
		a.closeHostedBtw()
		a.drawPrompt()
		return true
	}
	if a.menu != nil || k.Alt {
		return false
	}
	v := a.btw.view
	switch k.Name {
	case "up":
		v.Scroll(-1)
	case "down":
		v.Scroll(1)
	case "wheelup":
		v.Scroll(-wheelRows)
	case "wheeldown":
		v.Scroll(wheelRows)
	case "pageup":
		v.Page(-1)
	case "pagedown":
		v.Page(1)
	default:
		return false
	}
	a.drawPrompt()
	return true
}

func (a *attachUI) closeHostedBtw() {
	if a.btw != nil {
		a.btw.cancel()
		a.btw = nil
	}
}

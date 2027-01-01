package main

import (
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

const reconnectDuration = 1100 * time.Millisecond

type restartScreen struct {
	signal                      tui.Signal
	started, connected, painted time.Time
	ticker                      *time.Ticker
}

func (r *restartScreen) frames() <-chan time.Time {
	if r == nil {
		return nil
	}
	return r.ticker.C
}

func (u *attachUI) closeRestart() {
	if u.reconnect == nil {
		return
	}
	u.reconnect.ticker.Stop()
	u.reconnect = nil
	u.term.TrackHover(false)
	u.screen.Invalidate()
}

// The end of a drain wait can also mean failure. Only fresh model output
// confirms that the stream actually resumed.
func (u *attachUI) restartEvent(kind core.EventKind, now time.Time) {
	if u.draining {
		return
	}
	switch kind {
	case core.EvDelta, core.EvAssistant:
		if u.reconnect.connected.IsZero() {
			u.reconnect.connected = now
		}
	case core.EvRetry:
		u.closeRestart()
	case core.EvRunStart, core.EvToolStart, core.EvToolEnd, core.EvNotice, core.EvRunEnd, core.EvCheckStart, core.EvCheckEnd, core.EvDelivered, core.EvRunRecord:
		// Other events do not affect the reconnect banner.
	}
}

func (u *attachUI) paintRestart(now time.Time) bool {
	waiting := u.running && u.draining
	if !waiting {
		u.restartDismissed = false
	}
	if !waiting && u.reconnect == nil {
		return false
	}
	if u.restartDismissed || u.quitting || u.hostedExternalActive() || u.width < 50 || u.term.Height() < 18 ||
		u.question != nil || u.picker != nil || u.result != nil || u.help != nil || u.menu != nil ||
		u.agentPanel != nil || u.tasks != nil || u.btw != nil || u.screen.Searching() {
		u.closeRestart()
		return false
	}
	if u.reconnect == nil {
		u.reconnect = &restartScreen{started: now, ticker: time.NewTicker(40 * time.Millisecond)}
		u.term.TrackHover(true)
	}
	r := u.reconnect
	success := time.Duration(-1)
	if waiting {
		r.connected = time.Time{}
	} else if !r.connected.IsZero() {
		success = now.Sub(r.connected)
		if success >= reconnectDuration {
			u.closeRestart()
			return false
		}
	}
	if now.Sub(r.painted) >= 30*time.Millisecond {
		u.term.PaintSignal(r.signal.Frame(u.width, u.term.Height(), now.Sub(r.started), success))
		r.painted = now
	}
	return true
}

func (u *attachUI) restartKey(k tui.Key) bool {
	r := u.reconnect
	if r == nil {
		return k.Click != nil && k.Click.Hover
	}
	if c := k.Click; c != nil {
		action := "down"
		switch {
		case c.Hover:
			action = "hover"
		case c.Release:
			action = "up"
		case c.Drag:
			action = "drag"
		}
		r.signal.Pointer(c.Col, c.Row, action, time.Since(r.started))
		return true
	}
	if strings.HasPrefix(k.Name, "wheel") {
		return true
	}
	// Typing returns to the composer without losing the first keystroke.
	u.restartDismissed = true
	u.closeRestart()
	return false
}

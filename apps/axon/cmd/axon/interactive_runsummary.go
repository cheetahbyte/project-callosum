package main

import (
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

// beginRun starts counting an operation for its summary line.
func (a *attachUI) beginRun() {
	if a.track == nil {
		a.track = newRunTrack(time.Now(), a.state.Usage)
	}
}

// observeRun counts an event of the session's own run.
func (a *attachUI) observeRun(e core.Event) {
	if a.track != nil {
		a.track.observe(e)
	}
}

// endRun commits the summary line of the operation that finished with
// outcome, as operation_finished names it.
func (a *attachUI) endRun(outcome string) {
	t := a.track
	a.track = nil
	if t == nil || !a.runSummary {
		return
	}
	result, color := OutcomeDone, styleGreen
	switch outcome {
	case "aborted":
		result, color = OutcomeInterrupted, tui.StyleWarn
	case "failed":
		result, color = OutcomeFailed, tui.StyleError
	}
	st := t.stats(time.Now(), a.state.Usage, result)
	if result == OutcomeDone && st.Requests == 0 && st.Tools == 0 && st.Subagents == 0 {
		return
	}
	// The quiet view ends the run with its outcome when there is more to it
	// than the time; the detailed view with the full summary.
	a.flushToolGroup()
	l := newLayered(a.lastBlank)
	if marker, text := quietSummary(st, a.callWidth()); marker != "" {
		mc := color
		if st.Check == checkFailed {
			mc = tui.StyleError
		}
		l.add(quietView, []string{tui.StyleDim + mc + marker + tui.StyleFgOff + " " + text + tui.StyleReset})
	}
	if marker, text := runSummary(st, a.callWidth()); marker != "" {
		l.add(detailView, []string{tui.StyleDim + color + marker + tui.StyleFgOff + " " + text + tui.StyleReset})
	}
	if len(l.lines) > 0 {
		a.commit(l.lines...)
		a.lastBlank = false
	}
}

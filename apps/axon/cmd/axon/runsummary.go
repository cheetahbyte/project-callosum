package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/rivo/uniseg"
	"golang.org/x/term"

	"github.com/cheetahbyte/axon/internal/core"
)

type RunOutcome int

const (
	OutcomeDone RunOutcome = iota
	OutcomeInterrupted
	OutcomeFailed
)

// slowToolThreshold is how long a tool call must take for its duration to be shown.
const slowToolThreshold = 2 * time.Second

type runStats struct {
	Elapsed   time.Duration
	Usage     core.Usage
	Tools     int
	Reads     int
	Subagents int
	Scripts   int
	Requests  int
	Outcome   RunOutcome
	Changes   runChanges
	Check     checkOutcome
}

// checkOutcome is how the last check of a run ended, if one ran.
type checkOutcome int

const (
	checkUnknown checkOutcome = iota
	checkPassed
	checkFailed
)

// runChanges counts reported edits, not the net difference in a working tree.
type runChanges struct {
	files, added, removed int
	linesUnknown          bool
}

func formatDuration(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", float64(d/(100*time.Millisecond))/10)
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		s := int(d.Seconds())
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	m := int(d.Minutes())
	return fmt.Sprintf("%dh %02dm", m/60, m%60)
}

// slowToolSuffix is the duration shown after a tool call's result, or "" for a quick call.
func slowToolSuffix(d time.Duration) string {
	if d < slowToolThreshold {
		return ""
	}
	return "(" + formatDuration(d) + ")"
}

func usageDelta(before, after core.Usage) core.Usage {
	after.Sub(before)
	return after
}

func summaryTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

func summaryCost(c float64) string {
	switch {
	case c < 0.0005:
		return "<$0.001"
	case c < 1:
		return fmt.Sprintf("$%.3f", c)
	}
	return fmt.Sprintf("$%.2f", c)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// runSummary is the marker and the text of a run's summary line, with the
// least important parts dropped until the line fits width cells.
func runSummary(r runStats, width int) (marker, text string) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	marker, lead := "✓", ""
	switch r.Outcome {
	case OutcomeInterrupted:
		marker, lead = "■", "interrupted"
	case OutcomeFailed:
		marker, lead = "✗", "failed"
	case OutcomeDone:
		// OutcomeDone keeps the success marker.
	}
	head := []string{formatDuration(r.Elapsed)}
	if lead != "" {
		head = append([]string{lead}, head...)
	}
	u := r.Usage
	in := u.Input + u.CacheRead + u.CacheWrite
	for level := 0; level <= 8; level++ {
		parts := append([]string(nil), head...)
		if level < 4 {
			if r.Tools > 0 {
				s := plural(r.Tools, "tool", "tools")
				if r.Reads > 0 {
					s += " (" + plural(r.Reads, "read", "reads") + ")"
				}
				parts = append(parts, s)
			}
			if r.Subagents > 0 {
				parts = append(parts, plural(r.Subagents, "subagent", "subagents"))
			}
			if r.Scripts > 0 {
				parts = append(parts, plural(r.Scripts, "script", "scripts"))
			}
		}
		if level < 8 && r.Changes.files > 0 {
			parts = append(parts, plural(r.Changes.files, "file", "files")+" edited")
			if level < 5 && !r.Changes.linesUnknown {
				parts = append(parts, fmt.Sprintf("+%d −%d", r.Changes.added, r.Changes.removed))
			}
		}
		if level < 7 && in+u.Output > 0 {
			s := summaryTokens(in) + " in"
			if pct, ok := u.CacheHitPercent(); ok && level < 3 {
				s += fmt.Sprintf(" (%d%% cached)", pct)
			}
			parts = append(parts, s)
		}
		if level < 6 && in+u.Output > 0 {
			s := summaryTokens(u.Output) + " out"
			if u.Reasoning > 0 && level < 2 {
				s += " (" + summaryTokens(u.Reasoning) + " reasoning)"
			}
			parts = append(parts, s)
		}
		if level < 5 && u.Cost > 0 {
			parts = append(parts, summaryCost(u.Cost))
		}
		if level < 1 && r.Requests > 1 {
			parts = append(parts, fmt.Sprintf("%d requests", r.Requests))
		}
		text = strings.Join(parts, " · ")
		if uniseg.StringWidth(marker)+1+uniseg.StringWidth(text) <= width {
			return marker, text
		}
	}
	if room := width - uniseg.StringWidth(marker) - 1; room >= 2 {
		return marker, cutWidth(strings.Join(head, " · "), room)
	}
	return "", ""
}

// quietSummary is the marker and the text of the row that ends a run in
// the quiet view: how it ended, the last check, the lines edited, and the
// wall time, each only when known. It is empty for a run that ended
// normally without a check or an edit, which leaves nothing but the time.
func quietSummary(r runStats, width int) (marker, text string) {
	marker = "✓"
	var parts []string
	switch r.Outcome {
	case OutcomeInterrupted:
		marker, parts = "■", append(parts, "interrupted")
	case OutcomeFailed:
		marker, parts = "✗", append(parts, "failed")
	case OutcomeDone:
		// OutcomeDone keeps the success marker.
	}
	switch r.Check {
	case checkPassed:
		parts = append(parts, "Check passed")
	case checkFailed:
		parts = append(parts, "Check failed")
		if marker == "✓" {
			marker = "✗"
		}
	case checkUnknown:
		// checkUnknown adds nothing.
	}
	if c := r.Changes; c.files > 0 {
		if c.linesUnknown {
			parts = append(parts, plural(c.files, "file", "files")+" edited")
		} else {
			parts = append(parts, fmt.Sprintf("+%d −%d", c.added, c.removed))
		}
	}
	if len(parts) == 0 {
		return "", ""
	}
	parts = append(parts, formatDuration(r.Elapsed))
	room := width - uniseg.StringWidth(marker) - 1
	if room < 2 {
		return "", ""
	}
	return marker, cutWidth(strings.Join(parts, " · "), room)
}

// runTrack follows one run from the events the UI or `ask` already receives.
type runTrack struct {
	start                      time.Time
	base                       core.Usage
	tools, subagents, requests int
	reads, scripts             int
	output                     int
	edited                     map[string]struct{}
	changes                    runChanges
	check                      checkOutcome
}

func newRunTrack(now time.Time, base core.Usage) *runTrack {
	return &runTrack{start: now, base: base}
}

func (t *runTrack) observe(e core.Event) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	switch e.Kind {
	case core.EvAssistant:
		t.requests++
		if e.Message != nil && e.Message.Usage != nil {
			t.output += e.Message.Usage.Output
		}
	case core.EvToolStart:
		switch {
		case e.Call == nil:
			t.tools++
		case e.Call.Name == "Agent":
			t.subagents++
		default:
			t.tools++
			if e.Call.Name == "codemode" {
				t.scripts++
			}
		}
	case core.EvCheckEnd:
		if c := e.Check; c != nil && c.Command != "" && !c.Cancelled {
			t.check = checkFailed
			if c.Passed {
				t.check = checkPassed
			}
		}
	case core.EvToolEnd:
		if e.Read {
			t.reads++
		}
		if c := e.Change; c != nil && c.Path != "" {
			if t.edited == nil {
				t.edited = make(map[string]struct{})
			}
			t.edited[c.Path] = struct{}{}
			t.changes.added += c.Added
			t.changes.removed += c.Removed
			t.changes.linesUnknown = t.changes.linesUnknown || c.LineCountsUnknown
		}
	case core.EvRunStart, core.EvDelta, core.EvRetry, core.EvNotice, core.EvRunEnd, core.EvCheckStart, core.EvDelivered, core.EvRunRecord:
		// Other events do not change the run summary stats.
	}
}
func (t *runTrack) stats(now time.Time, total core.Usage, outcome RunOutcome) runStats {
	changes := t.changes
	changes.files = len(t.edited)
	return runStats{
		Elapsed: now.Sub(t.start), Usage: usageDelta(t.base, total), Changes: changes,
		Tools: t.tools, Reads: t.reads, Subagents: t.subagents, Scripts: t.scripts, Requests: t.requests, Outcome: outcome,
		Check: t.check,
	}
}

// printRunSummary writes the plain summary line to w, which is standard
// error; it is cut to the terminal's width when there is one.
func printRunSummary(w io.Writer, st runStats) {
	width := 1 << 20
	if cols, _, err := term.GetSize(int(os.Stderr.Fd())); err == nil && cols > 0 {
		width = cols - 1
	}
	if marker, text := runSummary(st, width); marker != "" {
		_, _ = fmt.Fprintln(w, marker, text)
	}
}

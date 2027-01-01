package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

// tickInterval is how often the working indicator moves while a run is
// active. No timer exists at any other time.
const tickInterval = 120 * time.Millisecond

var spinnerGlyphs = [...]string{"·", "✢", "✳", "✶", "✻", "✽"}

// spinnerGlyph is the glyph shown after d of work.
func spinnerGlyph(d time.Duration) string {
	return spinnerGlyphs[int(d/tickInterval)%len(spinnerGlyphs)]
}

// indicatorRow is the line above the input box: the glyph and the verb in the
// accent color, then in dim parentheses the elapsed time, the output tokens
// received so far when there are any, and the hint. When the line is too wide
// the tokens go first, then the elapsed time, then the hint, then the end of
// the verb.
func indicatorRow(glyph, verb string, elapsed time.Duration, output int, hint string, width int) string {
	var withTokens []string
	if elapsed >= 0 {
		withTokens = append(withTokens, formatElapsed(elapsed))
	}
	if output > 0 {
		withTokens = append(withTokens, "↓ "+tokens(output)+" tokens")
	}
	if hint != "" {
		withTokens = append(withTokens, hint)
	}
	variants := [][]string{withTokens}
	if output > 0 {
		variants = append(variants, without(withTokens, "↓ "+tokens(output)+" tokens"))
	}
	if hint != "" {
		variants = append(variants, []string{hint}, nil)
	}
	head := tui.StyleAccent + glyph + " " + verb + tui.StyleFgOff
	for _, parts := range variants {
		row := head
		if len(parts) > 0 {
			row += tui.StyleDim + " (" + strings.Join(parts, " · ") + ")" + tui.StyleReset
		}
		if tui.TextWidth(row) <= width {
			return row
		}
	}
	return tui.Truncate(head, width)
}

func without(parts []string, drop string) []string {
	var out []string
	for _, p := range parts {
		if p != drop {
			out = append(out, p)
		}
	}
	return out
}

func formatElapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm %02ds", s/60, s%60)
}

// workVerb says what the agent is doing, from the state the events leave.
func (a *attachUI) workVerb(now time.Time) string {
	switch {
	case a.compacting:
		return "Compacting…"
	case a.handoff:
		return "Writing the handoff…"
	case now.Before(a.retryAt):
		return fmt.Sprintf("Retrying in %ds…", int((a.retryAt.Sub(now)+time.Second-1)/time.Second))
	case len(a.tools) == 1:
		return "Running " + toolDisplayName(a.tools[0].call.Name) + "…"
	case len(a.tools) > 1:
		return fmt.Sprintf("Running %d tools…", len(a.tools))
	case a.mdStarted:
		return "Writing…"
	}
	return "Thinking…"
}

// indicator is the indicator row for now, or "" while no operation runs.
func (a *attachUI) indicator(now time.Time) string {
	if !a.running {
		return ""
	}
	d := now.Sub(a.runStart)
	return indicatorRow(spinnerGlyph(d), a.workVerb(now), d, a.outputToks, "esc to interrupt", a.callWidth())
}

func (a *attachUI) drawIndicator() { a.screen.SetIndicator(a.indicator(time.Now())) }

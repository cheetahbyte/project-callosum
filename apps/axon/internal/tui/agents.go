// Package tui implements Axon's terminal interface.
package tui

import (
	"fmt"
	"time"
)

// AgentState describes what a live agent is doing.
type AgentState int

const (
	// AgentNeedsInput indicates that the agent is waiting for input.
	AgentNeedsInput AgentState = iota
	// AgentWorking indicates that the agent is running.
	AgentWorking
)

// AgentRow is one live agent as the management panel shows it.
type AgentRow struct {
	ID, Name, Model, Activity string
	CanDelegate               bool
	State                     AgentState
	Age                       time.Duration
}

const (
	agentNameMax = 16
	agentGap     = 2
	workingGlyph = "✽"
)

var styleGreenFg = "\x1b[" + ColorGreen + "m"

// FormatAge writes d as 41s, 3m, or 1h 2m.
func FormatAge(d time.Duration) string {
	s := int(d / time.Second)
	switch {
	case s < 0:
		s = 0
		fallthrough
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	}
	return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
}

// Agents lists live agents for inspection of their status and stopping them.
type Agents struct {
	rows     []AgentRow
	sel, top int
	glyph    string
}

// NewAgents returns an empty agent panel.
func NewAgents() *Agents { return &Agents{glyph: workingGlyph} }

// Update replaces the rows, keeping the selection on the same agent.
func (a *Agents) Update(rows []AgentRow, glyph string) {
	id := ""
	if r, ok := a.Selected(); ok {
		id = r.ID
	}
	a.rows = rows
	a.sel = min(a.sel, max(0, len(rows)-1))
	for i, r := range rows {
		if r.ID == id {
			a.sel = i
		}
	}
	if glyph == "" {
		glyph = workingGlyph
	}
	a.glyph = glyph
}

// Move shifts the selection by d rows, stopping at either end.
func (a *Agents) Move(d int) { a.sel = max(0, min(len(a.rows)-1, a.sel+d)) }

// Selected returns the selected agent and reports whether there is one.
func (a *Agents) Selected() (AgentRow, bool) {
	if a.sel < 0 || a.sel >= len(a.rows) {
		return AgentRow{}, false
	}
	return a.rows[a.sel], true
}

// PanelTitle returns the panel title with the number of live agents.
func (a *Agents) PanelTitle(int) string {
	return styleBold + "Agents" + styleBoldOff + styleDim + fmt.Sprintf(" · %d running", len(a.rows)) + styleDimOff
}

// RenderMenu draws the visible agent rows at the given width and row limit.
func (a *Agents) RenderMenu(width, maxRows int) []string {
	l := newPanelLayout(max(1, width))
	if maxRows < 1 {
		return nil
	}
	if len(a.rows) == 0 {
		return []string{l.text(styleDim + "No running subagents." + styleDimOff)}
	}
	nameW, modelW, ageW := 0, 0, 0
	for _, r := range a.rows {
		nameW = max(nameW, displayWidth(escapeAll(r.Name)))
		modelW = max(modelW, displayWidth(escapeAll(r.Model)))
		ageW = max(ageW, displayWidth(FormatAge(r.Age)))
	}
	nameW = min(nameW, agentNameMax)
	// Keep the model visible before spending room on the current activity.
	available := l.content - 2 - nameW - ageW - 3*agentGap
	showRole := available >= stripRoleWidth+10
	if showRole {
		available -= stripRoleWidth
	}
	modelW = min(modelW, max(0, available))
	avail := min(len(a.rows), maxRows)
	a.top = scrollWindow(a.sel, a.top, len(a.rows), avail)
	entries := make([]panelEntry, 0, avail)
	for i := a.top; i < a.top+avail; i++ {
		r := a.rows[i]
		entries = append(entries, panelEntry{file: func(w int, sel bool) string {
			name := truncate(escapeAll(r.Name), nameW)
			name += spaces(nameW - displayWidth(name))
			if sel {
				name = StyleAccent + styleBold + name + styleBoldOff + StyleFgOff
			}
			glyph := StyleAccent + a.glyph + StyleFgOff
			if r.State == AgentNeedsInput {
				glyph = StyleWarn + "✻" + StyleFgOff
			}
			text := glyph + " "
			if showRole {
				text += agentRole(r.CanDelegate)
			}
			text += name
			if modelW > 0 {
				model := truncate(escapeAll(r.Model), modelW)
				text += spaces(agentGap) + styleDim + model + spaces(modelW-displayWidth(model)) + styleDimOff
			}
			age := FormatAge(r.Age)
			if actW := w - displayWidth(text) - ageW - 2*agentGap; actW > 0 {
				text += spaces(agentGap) + styleDim + truncate(escapeAll(r.Activity), actW) + styleDimOff
			}
			text += spaces(w-displayWidth(text)-displayWidth(age)) + styleDim + age + styleDimOff
			return truncate(text, w)
		}})
	}
	return l.entries(entries, a.sel-a.top, a.top > 0, a.top+avail < len(a.rows), false)
}

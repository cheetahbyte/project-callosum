package main

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

// agentActivity writes a tool call as the transcript's header does.
func agentActivity(name string, args json.RawMessage) string {
	disp := toolDisplayName(name)
	if arg := cleanLine(mainArgument(name, args)); arg != "" {
		return disp + "(" + arg + ")"
	}
	return disp
}

// agentRows lists only live agents, waiting questions first, then oldest first.
func agentRows(infos []agentinfo.Info, now time.Time) []tui.AgentRow {
	sorted := slices.DeleteFunc(slices.Clone(infos), func(in agentinfo.Info) bool {
		return in.State != agentinfo.StateWorking && in.State != agentinfo.StateNeedsInput
	})
	slices.SortStableFunc(sorted, func(a, b agentinfo.Info) int {
		if a.State != b.State {
			if a.State == agentinfo.StateNeedsInput {
				return -1
			}
			return 1
		}
		return a.Started.Compare(b.Started)
	})
	rows := make([]tui.AgentRow, len(sorted))
	for i, in := range sorted {
		state := tui.AgentWorking
		if in.State == agentinfo.StateNeedsInput {
			state = tui.AgentNeedsInput
		}
		rows[i] = tui.AgentRow{ID: in.ID, CanDelegate: in.CanDelegate, Name: agentNick(in), Model: tui.ModelLabel(cleanLine(in.Model)), Activity: cleanLine(in.Activity), State: state, Age: now.Sub(in.Started)}
	}
	return rows
}

// agentNick is the name an agent is shown under.
func agentNick(in agentinfo.Info) string {
	if in.Nick != "" {
		return in.Nick
	}
	return cleanLine(in.Name)
}

// stripAgents lists the strip's rows: questions first, then working agents,
// each in start order, then the agents that completed or failed since
// turnStart, the start of the current turn. glyph is the working icon of a running session;
// without one, each agent's icon steps with its tool calls, so it moves only
// when the agent does.
func stripAgents(infos []agentinfo.Info, now time.Time, glyph string, turnStart time.Time) (agents []tui.StripAgent) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	// A lead's snapshot includes its workers, even when their rows are hidden.
	byOwner := make(map[string]core.Usage)
	for _, in := range infos {
		if in.ParentID != "" {
			u := byOwner[in.ParentID]
			u.Add(in.Usage)
			byOwner[in.ParentID] = u
		}
	}
	row := func(in agentinfo.Info, end time.Time) tui.StripAgent {
		u := in.Usage
		u.Sub(byOwner[in.ID])
		return tui.StripAgent{Name: agentNick(in), CanDelegate: in.CanDelegate, Task: cleanLine(in.Description),
			Model: cleanLine(in.Model), Duration: formatElapsed(end.Sub(in.Started)),
			Tokens: tokens(max(0, u.Input+u.Output+u.CacheWrite)) + " tokens"}
	}
	var rowInfos []agentinfo.Info
	for _, state := range []agentinfo.State{agentinfo.StateNeedsInput, agentinfo.StateWorking} {
		for _, in := range infos {
			if in.State != state {
				continue
			}
			a := row(in, now)
			if state == agentinfo.StateNeedsInput {
				a.State, a.Activity = tui.StripNeedsInput, "asks: "+cleanLine(in.Activity)
			} else if a.Glyph = glyph; glyph == "" {
				a.Glyph = agentGlyphs[in.ToolUses%len(agentGlyphs)]
			}
			agents = append(agents, a)
			rowInfos = append(rowInfos, in)
		}
	}
	for _, in := range infos {
		if len(agents) == 0 || turnStart.IsZero() || in.Ended.Before(turnStart) {
			continue
		}
		a := row(in, in.Ended)
		switch in.State {
		case agentinfo.StateCompleted:
			a.State = tui.StripDone
		case agentinfo.StateFailed:
			a.State, a.Activity = tui.StripFailed, "failed: "+cleanLine(in.Activity)
		case agentinfo.StateWorking, agentinfo.StateNeedsInput, agentinfo.StateStopped, agentinfo.StatePaused:
			continue
		}
		agents = append(agents, a)
		rowInfos = append(rowInfos, in)
	}
	// Group workers beneath visible leads without changing the order of peers.
	// A worker whose owner is no longer visible remains a top-level row.
	leads := make(map[string]bool)
	for _, in := range rowInfos {
		if in.ParentID == "" {
			leads[in.ID] = true
		}
	}
	var grouped []tui.StripAgent
	for i, in := range rowInfos {
		if in.ParentID != "" && leads[in.ParentID] {
			continue
		}
		grouped = append(grouped, agents[i])
		if in.ParentID != "" {
			continue
		}
		for j, child := range rowInfos {
			if child.ParentID != "" && child.ParentID == in.ID {
				a := agents[j]
				a.Depth = 1
				grouped = append(grouped, a)
			}
		}
	}
	return grouped
}

// agentGlyphs leave out the spinner's ✻, which marks an agent that needs input.
var agentGlyphs = [...]string{"✢", "✳", "✶", "✽"}

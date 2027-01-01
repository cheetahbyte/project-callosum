package subagent

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"
)

// resultKeep bounds the result text a child keeps after its run ended.
const resultKeep = 8 << 10

// Snapshot lists every child started or resumed in this process, oldest
// start first. render writes a tool call for the Activity of a working child.
func (m *Manager) Snapshot(render func(name string, args json.RawMessage) string) []Info { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	m.mu.Lock()
	out := make([]Info, 0, len(m.children))
	for _, c := range m.children {
		in := Info{ID: c.id, CanDelegate: c.canDelegate, Nick: m.nick(c.id), Name: c.display, Model: c.model, Description: c.description, Started: c.started, Ended: c.ended, ToolUses: c.toolUses, Usage: c.usageNow()}
		switch {
		case c.status == statusWaiting && c.question != nil:
			in.State, in.Detail = StateNeedsInput, c.question.text
			in.Activity = firstLine(in.Detail)
		case live(c.status):
			in.State, in.Activity = StateWorking, "Thinking…"
			if c.status == statusQueued {
				in.Activity = "Waiting for a free slot…"
			}
			if c.lastCall != nil {
				in.Activity = c.lastCall.Name
				if render != nil {
					in.Activity = render(c.lastCall.Name, c.lastCall.Args)
				}
			}
		case c.status == statusError:
			in.State, in.Detail = StateFailed, c.err
			in.Activity = firstLine(c.err)
		case c.status == statusStopped:
			in.State, in.Detail, in.Activity = StateStopped, c.result, "Stopped"
			if in.Detail == "" {
				in.Detail = "Stopped before it finished."
			}
		case c.status == statusPaused:
			in.State, in.Activity = StatePaused, "Paused (turn limit)"
			in.Detail = orNoOutput(c.result) + pauseSuffix(c.pause)
		default:
			in.State, in.Detail = StateCompleted, c.result
			in.Activity = firstLine(c.result)
			if in.Detail == "" {
				in.Detail, in.Activity = "No output.", "No output."
			}
		}
		if m.owner != nil {
			in.ParentID = m.owner.id
		}
		out = append(out, in)
		if c.delegates != nil {
			out = append(out, c.delegates.Snapshot(render)...)
		}
	}
	m.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Stop cancels the run of a live child, which then ends as stopped. It
// reports whether id named a live child.
func (m *Manager) Stop(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.children[id]
	if c == nil {
		for _, owner := range m.children {
			if owner.delegates != nil && owner.delegates.Stop(id) {
				return true
			}
		}
		return false
	}
	return c.stop()
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

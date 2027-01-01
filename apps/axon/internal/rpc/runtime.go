package rpc

import (
	"slices"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/subagent"
)

// runtimeState is the part of a hub session's state that changes without a
// request: subagents, background jobs, MCP connections, usage, and the
// directory after a settled operation. The hub pushes it as runtime_changed
// whenever it differs from the last one sent, so a terminal never polls.
type runtimeState struct {
	runtimeScalars
	Agents []HostedAgent `json:"agents"`
}

type runtimeScalars struct {
	Cwd           string `json:"cwd"`
	SessionCwd    string `json:"session_cwd,omitempty"`
	Usage         usage  `json:"usage"`
	ContextTokens int    `json:"context_tokens,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	ChecksFailing bool   `json:"checks_failing,omitempty"`
	RunningJobs   int    `json:"running_jobs,omitempty"`
	MCPEnabled    int    `json:"mcp_enabled,omitempty"`
	MCPConnected  int    `json:"mcp_connected,omitempty"`
}

type runtimeChanged struct {
	Type string `json:"type"`
	runtimeState
}

// runtime reads the session's current runtime state. It runs on the
// dispatcher goroutine, which alone refreshes the MCP counts.
func (d *driver) runtime() runtimeState {
	s := d.sess
	var total core.Usage
	var infos []subagent.Info
	if s.Subagents != nil {
		total = s.Subagents.Usage()
		infos = s.Subagents.Snapshot(nil)
	} else {
		total = s.Agent.Usage()
	}
	rt := runtimeState{Agents: activeAgentSnapshot(infos, time.Now())}
	rt.Cwd, rt.Usage, rt.ContextWindow = s.Dir(), wireUsage(total), s.Info.ContextWindow
	if logCwd := s.Log.Cwd(); logCwd != "" && logCwd != rt.Cwd {
		rt.SessionCwd = logCwd
	}
	if s.Context != nil {
		rt.ContextTokens = s.Context.Tokens()
	}
	if s.Gate != nil {
		rt.ChecksFailing = s.Gate.Failing()
	}
	if s.Jobs != nil {
		rt.RunningJobs = s.Jobs.Running()
	}
	// Reading MCP state can read credential files, so it is counted again
	// only after the MCP tool reported a change.
	if d.mcpStale.Swap(false) {
		d.mcpEnabled, d.mcpConnected = 0, 0
		for _, st := range s.MCP().Snapshot() {
			if st.Enabled {
				d.mcpEnabled++
			}
			if st.Connected {
				d.mcpConnected++
			}
		}
	}
	rt.MCPEnabled, rt.MCPConnected = d.mcpEnabled, d.mcpConnected
	return rt
}

// fill copies rt into a state snapshot.
func (rt runtimeState) fill(st *stateResult) {
	st.Cwd, st.SessionCwd, st.Usage = rt.Cwd, rt.SessionCwd, rt.Usage
	st.ContextTokens, st.ContextWindow, st.ChecksFailing = rt.ContextTokens, rt.ContextWindow, rt.ChecksFailing
	st.RunningJobs, st.MCPEnabled, st.MCPConnected = rt.RunningJobs, rt.MCPEnabled, rt.MCPConnected
	st.Agents, st.RunningSubagents = rt.Agents, len(rt.Agents)
}

// sameRuntime ignores agent ages: a client adds the time since receipt.
func sameRuntime(a, b runtimeState) bool {
	return a.runtimeScalars == b.runtimeScalars && slices.EqualFunc(a.Agents, b.Agents, func(x, y HostedAgent) bool {
		x.AgeMS, y.AgeMS = 0, 0
		return x == y
	})
}

// syncRuntimeLocked sends rt to attached terminals unless it matches the
// last state sent, so each client holds the current state from the snapshot
// in its hello or state reply onward. The caller holds mu.
func (d *driver) syncRuntimeLocked(rt runtimeState) {
	if d.lastRuntime != nil && sameRuntime(*d.lastRuntime, rt) {
		return
	}
	d.lastRuntime = &rt
	for _, c := range d.clients {
		if c.kind == "tui" {
			d.sendToLocked(c, runtimeChanged{"runtime_changed", rt})
		}
	}
}

// pushRuntime publishes the runtime state after a wake or a settlement.
func (d *driver) pushRuntime() {
	if !d.multi {
		return
	}
	rt := d.runtime()
	d.mu.Lock()
	d.syncRuntimeLocked(rt)
	d.mu.Unlock()
}

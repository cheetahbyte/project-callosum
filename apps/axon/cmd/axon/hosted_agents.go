package main

import (
	"context"
	"errors"
	"time"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// hostedAgentView shows the runtime's live subagents. A current host pushes
// them with runtime_changed; an older one is read once per refresh, never on
// a timer.
type hostedAgentView struct {
	agentPanel          *tui.Agents
	agentSnapshot       []terminalapi.HostedAgent
	agentReceived       time.Time
	agentKnown          bool // agentSnapshot came from the host, not only a count
	agentLoading        bool
	agentRefreshPending bool
	agentUnsupported    bool
	agentLoadFailed     bool
}

func (a *attachUI) hostedAgents() {
	a.closeHostedBtw()
	a.help, a.menu, a.result = nil, nil, nil
	a.agentPanel = tui.NewAgents()
	a.refreshHostedRuntime()
	a.drawHostedAgents()
}

func (a *attachUI) hostedAgentsHint() string {
	switch {
	case a.agentUnsupported:
		return "Host does not support /agents · esc close"
	case a.agentLoadFailed:
		return "Could not refresh agents · esc close"
	case a.agentLoading && !a.agentKnown:
		return "Loading agents… · esc close"
	case !offers[agentControls](a.client):
		return "↑↓ select · esc close"
	default:
		return "↑↓ select · ctrl+x stop · esc close"
	}
}

func (a *attachUI) hostedAgentsKey(k tui.Key) bool {
	if a.agentPanel == nil {
		return false
	}
	switch k.Name {
	case "esc", "ctrl+c":
		a.agentPanel = nil
	case "up", "ctrl+p":
		a.agentPanel.Move(-1)
	case "down", "ctrl+n":
		a.agentPanel.Move(1)
	case "ctrl+x":
		agents, canStop := a.client.(agentControls)
		if row, ok := a.agentPanel.Selected(); ok && canStop {
			a.doRPC(func(ctx context.Context) (func(), error) {
				err := agents.StopAgent(ctx, row.ID)
				var rpcErr *terminalapi.Error
				if err != nil && (!errors.As(err, &rpcErr) || rpcErr.Code != "not_found") {
					return nil, err
				}
				// The child may have finished between selection and cancellation.
				// A current host pushes the change itself.
				return a.refreshHostedRuntime, nil
			})
		}
	}
	a.drawAll()
	return true
}

// setHostedAgents takes the agents of a hello or state snapshot. A host
// without runtime updates sends none; its count stays in RunningSubagents.
func (a *attachUI) setHostedAgents(agents []terminalapi.HostedAgent) {
	if !a.state.RuntimeUpdates {
		return
	}
	a.agentSnapshot, a.agentReceived, a.agentKnown = agents, time.Now(), true
	a.drawHostedAgents()
}

// applyRuntime takes a runtime_changed push: the host's subagents, jobs,
// MCP counts, usage, and directory as of now.
func (a *attachUI) applyRuntime(r *terminalapi.RuntimeState) {
	if r == nil {
		return
	}
	cwd := a.state.Cwd
	r.Apply(&a.state)
	a.state.RuntimeUpdates = true
	if a.state.Cwd != cwd {
		a.resetHostedFiles()
		a.refreshGit()
	}
	a.agentSnapshot, a.agentReceived, a.agentKnown = r.Agents, time.Now(), true
	a.drawAll()
}

// refreshHostedRuntime reads agents and state once from a host that does not
// push runtime_changed. Coalesce changes during a read into one follow-up
// so parallel launches cannot leave the first snapshot on screen.
func (a *attachUI) refreshHostedRuntime() { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	if a.client == nil || a.state.RuntimeUpdates {
		return
	}
	if a.agentLoading {
		a.agentRefreshPending = true
		return
	}
	a.agentLoading = true
	client := a.client
	lister, ok := client.(agentLister)
	a.agentUnsupported = a.agentUnsupported || !ok
	unsupported := a.agentUnsupported
	a.doRPC(func(ctx context.Context) (func(), error) {
		var agents []terminalapi.HostedAgent
		var agentErr error
		if !unsupported {
			agents, agentErr = lister.Agents(ctx)
		}
		st, stateErr := client.State(ctx)
		return func() {
			a.agentLoading = false
			if stateErr == nil && !a.state.RuntimeUpdates {
				if st.Cwd != a.state.Cwd {
					a.resetHostedFiles()
				}
				a.state = st
				a.refreshGit()
			}
			if !unsupported {
				a.agentLoadFailed = agentErr != nil
				var rpcErr *terminalapi.Error
				a.agentUnsupported = errors.As(agentErr, &rpcErr) && rpcErr.Code == "unknown_method"
				if agentErr == nil {
					a.agentSnapshot, a.agentReceived, a.agentKnown = agents, time.Now(), true
				}
			}
			a.drawAll()
			if a.agentRefreshPending {
				a.agentRefreshPending = false
				a.refreshHostedRuntime()
			}
		}, nil
	})
}

// hostedAgentCount prefers the agent list over the count of a hello or state
// reply from a host without runtime updates.
func (a *attachUI) hostedAgentCount() int {
	if a.agentKnown {
		return len(a.agentSnapshot)
	}
	return a.state.RunningSubagents
}

// drawHostedAgents animates the agents box and the /agents panel from the
// last snapshot; it reads nothing from the host.
func (a *attachUI) drawHostedAgents() {
	// Use the run's ticker while it is active. Only confirmed live agents
	// keep a ticker after the root operation has finished.
	if !a.running {
		switch {
		case len(a.agentSnapshot) > 0 && a.ticker == nil && a.choice == nil:
			a.startTick()
		case len(a.agentSnapshot) == 0 && a.ticker != nil:
			a.stopTick()
		}
	}
	now := time.Now()
	elapsed := now.Sub(a.agentReceived)
	glyph := agentGlyphs[int(now.UnixNano()/int64(2*tickInterval))%len(agentGlyphs)]
	if a.agentPanel != nil {
		a.agentPanel.Update(hostedAgentRows(a.agentSnapshot, now, elapsed), glyph)
	}
	var strip []string
	if len(a.agentSnapshot) > 0 {
		if room := a.screen.StripRoom(); room > 0 {
			strip = tui.StripRows(a.agentStrip(elapsed, glyph), a.boxWidth(), room)
			if len(strip) > room {
				strip = nil
			}
		}
	}
	a.screen.SetStrip(strip)
}

// Adapt the snapshot once. The host already deducted worker usage from its
// lead, so restore the inclusive count expected by the strip formatter.
func agentInfos(agents []terminalapi.HostedAgent, now time.Time, elapsed time.Duration) []agentinfo.Info {
	infos := make([]agentinfo.Info, len(agents))
	workers := make(map[string]int)
	for i, in := range agents {
		infos[i] = agentinfo.Info{ID: in.ID, ParentID: in.ParentID, CanDelegate: in.CanDelegate, Name: in.Name, Model: in.Model, Description: in.Task, Activity: in.Activity, State: in.State, Started: now.Add(-time.Duration(in.AgeMS)*time.Millisecond - elapsed)}
		infos[i].Usage.Input = in.Tokens
		if in.ParentID != "" {
			workers[in.ParentID] += in.Tokens
		}
	}
	for i := range infos {
		infos[i].Usage.Input += workers[infos[i].ID]
	}
	return infos
}

// agentStrip is the strip's rows, without token counts that a Callosum host
// does not report.
func (a *attachUI) agentStrip(elapsed time.Duration, glyph string) []tui.StripAgent {
	strip := hostedAgentStrip(a.agentSnapshot, elapsed, glyph)
	if a.target.callosum {
		for i := range strip {
			strip[i].Tokens = ""
		}
	}
	return strip
}

func hostedAgentRows(agents []terminalapi.HostedAgent, now time.Time, elapsed time.Duration) []tui.AgentRow {
	return agentRows(agentInfos(agents, now, elapsed), now)
}
func hostedAgentStrip(agents []terminalapi.HostedAgent, elapsed time.Duration, glyph string) []tui.StripAgent {
	now := time.Now()
	return stripAgents(agentInfos(agents, now, elapsed), now, glyph, time.Time{})
}

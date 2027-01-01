package main

import (
	"context"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/tui"
)

const mcpProbeWait = 2 * time.Minute

type mcpProber interface {
	ConfiguredMCP(ctx context.Context) (client.ConfiguredMCP, error)
	ProbeMCP(ctx context.Context, name string) (client.MCPProbe, error)
}

func offersMCP(s terminalSession) bool {
	return offers[mcpControls](s) || offers[mcpProber](s)
}

type mcpProbes struct {
	prober  mcpProber
	ctx     context.Context
	cancel  context.CancelFunc
	servers []client.ConfiguredMCPServer
	results map[string]client.MCPProbe
}

func (a *attachUI) listConfiguredMCP(prober mcpProber) {
	a.doRPC(func(ctx context.Context) (func(), error) {
		configured, err := prober.ConfiguredMCP(ctx)
		if err != nil {
			return nil, err
		}
		return func() { a.openMCPProbes(prober, configured) }, nil
	})
}

func (a *attachUI) openMCPProbes(prober mcpProber, configured client.ConfiguredMCP) {
	for _, problem := range configured.Problems {
		a.notice(tui.StyleWarn, "MCP: "+cleanLine(problem))
	}
	if len(configured.Servers) == 0 && len(configured.Problems) == 0 {
		a.notice(tui.StyleDim, "No enabled MCP servers are configured in mcp.json.")
	}
	covered := a.picker != nil || a.choice != nil || a.help != nil || a.result != nil || a.menu != nil || a.tasks != nil || a.agentPanel != nil || a.mcpPanel != nil
	if len(configured.Servers) > 0 && !covered {
		ctx, cancel := context.WithCancel(context.Background())
		a.mcpPanel = &mcpPanel{MCP: tui.NewMCP(), busy: map[string]string{}, probes: &mcpProbes{
			prober: prober, ctx: ctx, cancel: cancel, servers: configured.Servers, results: map[string]client.MCPProbe{},
		}}
		a.mcpPanel.renderProbes()
	}
	a.drawAll()
}

func (p *mcpPanel) renderProbes() {
	rows := make([]tui.MCPRow, len(p.probes.servers))
	for i, s := range p.probes.servers {
		rows[i] = tui.MCPRow{Name: cleanLine(s.Name), Target: cleanLine(s.Transport)}
		result, probed := p.probes.results[s.Name]
		switch {
		case p.busy[s.Name] != "":
			rows[i].State, rows[i].Status = tui.MCPWaiting, p.busy[s.Name]
		case s.State != client.MCPConfigured:
			rows[i].State, rows[i].Status = tui.MCPFailed, withReason("unusable", s.Reason)
		case probed:
			rows[i].State, rows[i].Status = mcpProbeStatus(result)
		default:
			rows[i].State, rows[i].Status = tui.MCPWaiting, "configured, not probed"
		}
	}
	p.Update(rows, fmt.Sprintf("%d configured", len(rows)))
}

func mcpProbeStatus(r client.MCPProbe) (tui.MCPState, string) {
	at := r.CheckedAt.Local().Format("15:04") + " "
	switch r.Status {
	case client.MCPProbeOK:
		text := at + "answered, " + plural(len(r.Tools), "tool", "tools")
		if r.Incomplete {
			text = withReason(text+", list incomplete", r.Reason)
		}
		return tui.MCPConnected, text
	case client.MCPProbeLoginRequired:
		if r.Reason != "" {
			return tui.MCPNeedsLogin, at + cleanLine(r.Reason)
		}
		return tui.MCPNeedsLogin, at + "needs login"
	case client.MCPProbeHeaderRejected:
		return tui.MCPFailed, withReason(at+"header rejected", r.Reason)
	case client.MCPProbeTimedOut:
		return tui.MCPFailed, withReason(at+"timed out", r.Reason)
	case client.MCPProbeUnusable:
		return tui.MCPFailed, withReason(at+"unusable", r.Reason)
	case client.MCPProbeFailed:
		return tui.MCPFailed, withReason(at+"failed", r.Reason)
	}
	return tui.MCPFailed, withReason(at+cleanLine(string(r.Status)), r.Reason)
}

func withReason(text, reason string) string {
	if reason == "" {
		return text
	}
	return text + ": " + cleanLine(reason)
}

func (p *mcpPanel) probeTarget() (string, bool) {
	row, ok := p.Selected()
	if !ok {
		return "", false
	}
	for _, s := range p.probes.servers {
		if cleanLine(s.Name) == row.Name {
			return s.Name, s.State == client.MCPConfigured && p.busy[s.Name] == ""
		}
	}
	return "", false
}

func (p *mcpPanel) probeKeys() string {
	if _, ok := p.probeTarget(); ok {
		return "p probe · esc close"
	}
	return "esc close"
}

func (a *attachUI) mcpProbeKey(k tui.Key) {
	p := a.mcpPanel
	switch {
	case k.Name == "esc" || k.Name == "ctrl+c":
		p.probes.cancel()
		a.mcpPanel = nil
	case k.Name == "up" || k.Name == "ctrl+p":
		p.Move(-1)
	case k.Name == "down" || k.Name == "ctrl+n":
		p.Move(1)
	case k.Rune == 'p' && !k.Alt:
		a.probeSelectedMCP()
	}
	a.drawAll()
}

func (a *attachUI) probeSelectedMCP() {
	p := a.mcpPanel
	name, ok := p.probeTarget()
	if !ok {
		return
	}
	p.busy[name] = "probing…"
	p.renderProbes()
	session, results := a.client, a.rpcResults
	go func() {
		ctx, cancel := context.WithTimeout(p.probes.ctx, mcpProbeWait)
		defer cancel()
		result, err := p.probes.prober.ProbeMCP(ctx, name)
		done := func() {
			if a.mcpPanel != p {
				return
			}
			delete(p.busy, name)
			if err != nil {
				delete(p.probes.results, name)
				a.notice(tui.StyleWarn, "MCP server "+cleanLine(name)+": "+cleanLine(err.Error()))
			} else {
				p.probes.results[name] = result
			}
			p.renderProbes()
			a.drawAll()
		}
		select {
		case results <- attachRPCResult{fn: done}:
		case <-session.Done():
		}
	}()
}

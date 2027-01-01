package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

var styleGreen = "\x1b[" + tui.ColorGreen + "m"

// mcpLoginWait bounds a login from the MCP panel: the user finishes it in the
// browser, and the runtime gives up after five minutes.
const mcpLoginWait = 5*time.Minute + 15*time.Second

func mcpSegmentText(connected, enabled int) string {
	if enabled == 0 {
		return ""
	}
	return fmt.Sprintf("mcp %d/%d", connected, enabled)
}

// mcpPanel is the open /mcp panel: the runtime's last status reply, and the
// actions this client started that have not replied yet.
type mcpPanel struct {
	*tui.MCP
	status  terminalapi.MCPStatus
	busy    map[string]string // server name to what is running on it
	loading bool
	probes  *mcpProbes
}

// cmdMCP asks the runtime for its MCP servers and opens the panel on them.
func (a *attachUI) cmdMCP() {
	if prober, ok := a.client.(mcpProber); ok {
		a.listConfiguredMCP(prober)
		return
	}
	servers, ok := capability[mcpControls](a, "/mcp")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		status, err := servers.MCPStatus(ctx)
		if err != nil {
			return nil, err
		}
		return func() { a.openMCPPanel(status) }, nil
	})
}

func (a *attachUI) openMCPPanel(status terminalapi.MCPStatus) {
	if len(status.Servers) == 0 {
		a.notice(tui.StyleDim, "No MCP servers are configured in mcp.json.")
		a.drawAll()
		return
	}
	// The reply can arrive while a different panel is open. Do not steal it.
	if a.picker != nil || a.choice != nil || a.help != nil || a.result != nil || a.menu != nil || a.tasks != nil {
		return
	}
	a.mcpPanel = &mcpPanel{MCP: tui.NewMCP(), busy: map[string]string{}}
	a.mcpPanel.update(status)
	a.drawAll()
}

// mcpStateChanged reads the servers again when the panel is open, after the
// runtime reported a change in its MCP counts.
func (a *attachUI) mcpStateChanged() {
	p := a.mcpPanel
	if p == nil || p.loading {
		return
	}
	servers, ok := a.client.(mcpControls)
	if !ok {
		return
	}
	p.loading = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		status, err := servers.MCPStatus(ctx)
		return func() {
			p.loading = false
			if a.mcpPanel != p {
				return
			}
			if err != nil {
				a.notice(tui.StyleError, err.Error())
			} else {
				p.update(status)
			}
			a.drawAll()
		}, nil
	})
}

func (p *mcpPanel) update(status terminalapi.MCPStatus) {
	p.status = status
	p.render()
}

func (p *mcpPanel) render() {
	rows := make([]tui.MCPRow, len(p.status.Servers))
	for i, s := range p.status.Servers {
		rows[i] = mcpMenuRow(s, p.busy[s.Name])
	}
	p.Update(rows, fmt.Sprintf("%d/%d connected", p.status.Connected, p.status.Enabled))
}

// selected is the server of the selected row, if it is not busy.
func (p *mcpPanel) selected() (terminalapi.MCPServer, bool) {
	r, ok := p.Selected()
	if !ok {
		return terminalapi.MCPServer{}, false
	}
	for _, s := range p.status.Servers {
		if cleanLine(s.Name) == r.Name {
			return s, p.busy[s.Name] == ""
		}
	}
	return terminalapi.MCPServer{}, false
}

// mcpKeys are the keys that act on the selected server, for the row below
// the input box.
func (a *attachUI) mcpKeys() string {
	if a.mcpPanel.probes != nil {
		return a.mcpPanel.probeKeys()
	}
	var keys []string
	if s, ok := a.mcpPanel.selected(); ok {
		for _, act := range s.Actions {
			switch act {
			case terminalapi.MCPReconnect:
				keys = append(keys, "r reconnect")
			case terminalapi.MCPLogin:
				keys = append(keys, "l log in")
			case terminalapi.MCPDisable:
				keys = append(keys, "d disable")
			case terminalapi.MCPEnable:
				keys = append(keys, "d enable")
			}
		}
	}
	return strings.Join(append(keys, "esc close"), " · ")
}

// mcpMenuRow is the row of the panel for s; busy, when set, is the action
// running on it.
func mcpMenuRow(s terminalapi.MCPServer, busy string) tui.MCPRow {
	r := tui.MCPRow{Name: cleanLine(s.Name), Target: cleanLine(s.Target)}
	r.State, r.Status = mcpStatus(s)
	if busy != "" {
		r.State, r.Status = tui.MCPWaiting, busy
	}
	return r
}

// mcpStatus is how s is marked and its state in a few words.
func mcpStatus(s terminalapi.MCPServer) (tui.MCPState, string) {
	switch s.Status {
	case terminalapi.MCPOff:
		return tui.MCPOff, "off for this session"
	case terminalapi.MCPConfiguredDisabled:
		return tui.MCPOff, "disabled in mcp.json"
	case terminalapi.MCPTokenRejected:
		return tui.MCPFailed, "the client token was rejected"
	case terminalapi.MCPHeaderRejected:
		return tui.MCPFailed, "the Authorization header in mcp.json was rejected"
	case terminalapi.MCPLoginRequired:
		return tui.MCPNeedsLogin, "needs login"
	case terminalapi.MCPTimedOut:
		return tui.MCPFailed, "timed out"
	case terminalapi.MCPFailed:
		return tui.MCPFailed, "connection or discovery failed"
	case terminalapi.MCPConnected:
		if s.ToolCount != nil {
			return tui.MCPConnected, plural(*s.ToolCount, "tool", "tools")
		}
		return tui.MCPConnected, "connected"
	case terminalapi.MCPDisconnected:
		return tui.MCPWaiting, "not connected yet"
	default:
		return tui.MCPWaiting, "not connected yet"
	}
}

func (a *attachUI) mcpKey(k tui.Key) {
	p := a.mcpPanel
	if p.probes != nil {
		a.mcpProbeKey(k)
		return
	}
	switch {
	case k.Name == "esc" || k.Name == "ctrl+c":
		a.mcpPanel = nil
	case k.Name == "up" || k.Name == "ctrl+p":
		p.Move(-1)
	case k.Name == "down" || k.Name == "ctrl+n":
		p.Move(1)
	case k.Alt || k.Rune == 0:
	default:
		s, ok := p.selected()
		if !ok {
			break
		}
		has := func(act terminalapi.MCPAction) bool {
			return slices.Contains(s.Actions, act)
		}
		switch {
		case k.Rune == 'r' && has(terminalapi.MCPReconnect):
			a.actOnMCP(s.Name, terminalapi.MCPReconnect, "reconnecting…")
		case k.Rune == 'l' && has(terminalapi.MCPLogin):
			a.actOnMCP(s.Name, terminalapi.MCPLogin, "logging in, finish in the browser…")
		case k.Rune == 'd' && has(terminalapi.MCPDisable):
			a.actOnMCP(s.Name, terminalapi.MCPDisable, "disabling…")
		case k.Rune == 'd' && has(terminalapi.MCPEnable):
			a.actOnMCP(s.Name, terminalapi.MCPEnable, "connecting…")
		}
	}
	a.drawAll()
}

// actOnMCP asks the runtime to act on the server called name, with its row
// showing busy until the reply. A login waits for the browser, so it is not
// bound by the usual request timeout.
func (a *attachUI) actOnMCP(name string, action terminalapi.MCPAction, busy string) {
	servers, ok := capability[mcpControls](a, "/mcp")
	if !ok {
		return
	}
	p := a.mcpPanel
	p.busy[name] = busy
	p.render()
	wait := 15 * time.Second
	if action == terminalapi.MCPLogin {
		wait = mcpLoginWait
	}
	client, results := a.client, a.rpcResults
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		status, err := servers.ActOnMCP(ctx, name, action)
		done := func() {
			delete(p.busy, name)
			if err != nil {
				a.notice(tui.StyleWarn, "MCP server "+cleanLine(name)+": "+cleanLine(err.Error()))
			}
			if err == nil {
				p.update(status)
			} else {
				p.render()
			}
			a.drawAll()
		}
		select {
		case results <- attachRPCResult{fn: done}:
		case <-client.Done():
		}
	}()
}

package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = sgr.ReplaceAllString(l, "")
	}
	return out
}

func intp(n int) *int { return &n }

func sampleServers() []terminalapi.MCPServer {
	return []terminalapi.MCPServer{
		{Name: "docs", Target: "example.com", Status: terminalapi.MCPConnected, ToolCount: intp(8), Actions: []terminalapi.MCPAction{terminalapi.MCPReconnect, terminalapi.MCPLogin, terminalapi.MCPDisable}},
		{Name: "files", Target: "fs-server", Status: terminalapi.MCPDisconnected, Actions: []terminalapi.MCPAction{terminalapi.MCPReconnect, terminalapi.MCPDisable}},
		{Name: "gated", Target: "gated.test", Status: terminalapi.MCPLoginRequired, Actions: []terminalapi.MCPAction{terminalapi.MCPReconnect, terminalapi.MCPLogin, terminalapi.MCPDisable}},
		{Name: "down", Target: "127.0.0.1", Status: terminalapi.MCPFailed, Actions: []terminalapi.MCPAction{terminalapi.MCPReconnect, terminalapi.MCPDisable}},
		{Name: "slow", Target: "slow.test", Status: terminalapi.MCPTimedOut},
		{Name: "paused", Target: "paused.test", Status: terminalapi.MCPOff, Actions: []terminalapi.MCPAction{terminalapi.MCPEnable}},
		{Name: "old", Target: "old.test", Status: terminalapi.MCPConfiguredDisabled},
		{Name: "evil\x1b[2J", Target: "x\x1b[31m", Status: terminalapi.MCPDisconnected},
	}
}

func TestMCPMenuShowsEveryState(t *testing.T) {
	p := &mcpPanel{MCP: tui.NewMCP(), busy: map[string]string{}}
	p.update(terminalapi.MCPStatus{Servers: sampleServers(), Connected: 1, Enabled: 4})
	text := strings.Join(plain(append([]string{p.PanelTitle(100)}, p.RenderMenu(100, 20)...)), "\n")
	for _, want := range []string{
		"1/4 connected",
		"docs", "example.com", "8 tools",
		"files", "fs-server", "not connected yet",
		"gated", "needs login",
		"down", "connection or discovery failed",
		"slow", "timed out",
		"paused", "off for this session",
		"old", "disabled in mcp.json",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("menu lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b[2J") || strings.Contains(text, "\x1b[31m") {
		t.Error("control sequences from the runtime reach the terminal")
	}
}

func TestMCPBusyRowShowsTheRunningAction(t *testing.T) {
	r := mcpMenuRow(sampleServers()[0], "reconnecting…")
	if r.State != tui.MCPWaiting || r.Status != "reconnecting…" {
		t.Errorf("a running action does not show: %+v", r)
	}
	if state, status := mcpStatus(terminalapi.MCPServer{Status: terminalapi.MCPConnected}); state != tui.MCPConnected || status != "connected" {
		t.Errorf("unlisted connected server = %v %q", state, status)
	}
	if state, _ := mcpStatus(terminalapi.MCPServer{Status: terminalapi.MCPHeaderRejected}); state != tui.MCPFailed {
		t.Errorf("rejected header = %v, want failed", state)
	}
}

func TestMCPKeysFollowTheOfferedActions(t *testing.T) {
	a := &attachUI{mcpPanel: &mcpPanel{MCP: tui.NewMCP(), busy: map[string]string{}}}
	a.mcpPanel.update(terminalapi.MCPStatus{Servers: sampleServers()})
	want := []string{
		"r reconnect · l log in · d disable · esc close", // docs
		"r reconnect · d disable · esc close",            // files
		"r reconnect · l log in · d disable · esc close", // gated
		"r reconnect · d disable · esc close",            // down
		"esc close",                                      // slow: no actions offered
		"d enable · esc close",                           // paused
		"esc close",                                      // old
	}
	for i, w := range want {
		if got := a.mcpKeys(); got != w {
			t.Errorf("row %d keys = %q, want %q", i, got, w)
		}
		a.mcpPanel.Move(1)
	}
	a.mcpPanel.Move(-100)
	a.mcpPanel.busy["docs"] = "reconnecting…"
	if got := a.mcpKeys(); got != "esc close" {
		t.Errorf("a busy server offers %q", got)
	}
}

func TestMCPSegmentText(t *testing.T) {
	for _, c := range []struct {
		connected, enabled int
		want               string
	}{
		{0, 0, ""},
		{0, 2, "mcp 0/2"},
		{1, 2, "mcp 1/2"},
		{3, 3, "mcp 3/3"},
	} {
		if got := mcpSegmentText(c.connected, c.enabled); got != c.want {
			t.Errorf("mcpSegmentText(%d, %d) = %q, want %q", c.connected, c.enabled, got, c.want)
		}
	}
}

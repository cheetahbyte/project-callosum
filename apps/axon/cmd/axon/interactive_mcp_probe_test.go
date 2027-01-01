package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

type mcpHost struct {
	health     bool
	configured client.ConfiguredMCP
	lists      chan string
	probes     chan string
	replies    chan client.MCPProbe
	stopped    chan string
}

func startMCPConversation(t *testing.T, h *mcpHost) (*conversation, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AXON_HOME", home)
	t.Setenv("HOME", t.TempDir())
	h.lists, h.probes = make(chan string, 8), make(chan string, 8)
	h.replies, h.stopped = make(chan client.MCPProbe, 8), make(chan string, 8)
	workspace := t.TempDir()
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/host", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, client.HostInfo{Durable: true, Workspace: workspace, AxonMCP: true, MCPHealth: h.health})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"version": 1, "models": []client.Model{}})
	})
	mux.HandleFunc("POST /v1/mcp/servers", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.lists <- in["axon_home"]
		reply(w, struct {
			Version int `json:"version"`
			client.ConfiguredMCP
		}{1, h.configured})
	})
	mux.HandleFunc("POST /v1/mcp/probe", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.probes <- in["name"] + " " + in["axon_home"]
		select {
		case result := <-h.replies:
			if result.Status == "" {
				w.WriteHeader(http.StatusBadRequest)
				reply(w, map[string]any{"error": map[string]any{"code": "invalid_request", "message": "no longer configured"}})
				return
			}
			reply(w, struct {
				Version int `json:"version"`
				client.MCPProbe
			}{1, result})
		case <-r.Context().Done():
			h.stopped <- in["name"]
		}
	})
	dir, err := os.MkdirTemp("", "callosum")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: conversationWait}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	sdk, err := client.Open(t.Context(), client.Options{Socket: socket})
	if err != nil {
		t.Fatal(err)
	}
	s := newCallosumSession(t.Context(), sdk)
	t.Cleanup(func() { _ = s.Close() })
	s.useAxonMCP(home)
	state := terminalapi.StateResult{Cwd: workspace, RuntimeUpdates: true}
	c := converse(t, &memorySession{notes: s.notes}, s, sessionTarget{dir: workspace, callosum: true}, state)
	s.notes <- terminalapi.Notification{ApplyReply: func() { c.ui.screen.EndStart() }}
	c.view()
	return c, home
}

func (c *conversation) mcpPanel() (rows, keys string) {
	c.t.Helper()
	type shown struct{ rows, keys string }
	seen := make(chan shown, 1)
	c.s.notes <- terminalapi.Notification{ApplyReply: func() {
		var v shown
		if p := c.ui.mcpPanel; p != nil {
			v.rows = plainText(append([]string{p.PanelTitle(160)}, p.RenderMenu(160, 20)...))
			v.keys = c.ui.mcpKeys()
		}
		seen <- v
	}}
	v := callosumReceive(c.t, seen, "MCP panel")
	return v.rows, v.keys
}

func (c *conversation) awaitMCP(want string) string {
	c.t.Helper()
	var rows string
	c.await("MCP panel with "+want, func(shownView) bool {
		rows, _ = c.mcpPanel()
		return strings.Contains(rows, want)
	})
	return rows
}

func twoMCPServers() client.ConfiguredMCP {
	return client.ConfiguredMCP{Servers: []client.ConfiguredMCPServer{
		{Name: "docs", Transport: "http", State: client.MCPConfigured},
		{Name: "old", State: client.MCPUnusable, Reason: "its transport is not supported"},
	}}
}

func TestCallosumMCPListsWithoutProbing(t *testing.T) {
	h := &mcpHost{health: true, configured: twoMCPServers()}
	h.configured.Problems = []string{"a file was left out"}
	c, home := startMCPConversation(t, h)
	c.say("/mcp")
	rows := c.awaitMCP("docs")
	for _, want := range []string{"2 configured", "http", "configured, not probed", "unusable: its transport is not supported"} {
		if !strings.Contains(rows, want) {
			t.Errorf("panel lacks %q:\n%s", want, rows)
		}
	}
	if strings.Contains(rows, "connected") {
		t.Errorf("the listing claims connections:\n%s", rows)
	}
	if got := callosumReceive(t, h.lists, "listing"); got != home {
		t.Errorf("listed home %q, want %q", got, home)
	}
	if v := c.view(); !strings.Contains(v.transcript, "a file was left out") {
		t.Errorf("the configuration problem is hidden:\n%s", v.transcript)
	}
	c.press(tui.Key{Name: "down"})
	if _, keys := c.mcpPanel(); keys != "esc close" {
		t.Errorf("an unusable server offers %q", keys)
	}
	c.press(tui.Key{Rune: 'p'})
	c.press(tui.Key{Name: "esc"})
	if rows, _ := c.mcpPanel(); rows != "" {
		t.Error("Esc left the panel open")
	}
	if len(h.probes) != 0 {
		t.Errorf("probed %q", <-h.probes)
	}
}

func TestCallosumMCPProbesOnlyTheSelectedServerOnRequest(t *testing.T) {
	h := &mcpHost{health: true, configured: twoMCPServers()}
	c, home := startMCPConversation(t, h)
	c.say("/mcp")
	c.awaitMCP("docs")
	if _, keys := c.mcpPanel(); keys != "p probe · esc close" {
		t.Fatalf("keys = %q", keys)
	}
	c.press(tui.Key{Rune: 'p'})
	if got := callosumReceive(t, h.probes, "probe"); got != "docs "+home {
		t.Fatalf("probe = %q", got)
	}
	c.awaitMCP("probing…")
	c.press(tui.Key{Rune: 'p'})
	checked := time.Date(2027, 1, 1, 9, 30, 0, 0, time.Local)
	h.replies <- client.MCPProbe{Name: "docs", Status: client.MCPProbeOK, Tools: []string{"a", "b"}, CheckedAt: checked}
	c.awaitMCP("09:30 answered, 2 tools")
	if len(h.probes) != 0 {
		t.Error("a second probe started while the first was running")
	}

	c.press(tui.Key{Rune: 'p'})
	h.replies <- client.MCPProbe{}
	c.await("the refused probe", func(v shownView) bool { return strings.Contains(v.transcript, "no longer configured") })
	if rows, _ := c.mcpPanel(); strings.Contains(rows, "answered") || !strings.Contains(rows, "not probed") {
		t.Errorf("an old result outlived a failed probe:\n%s", rows)
	}
}

func TestClosingTheMCPPanelStopsItsProbe(t *testing.T) {
	h := &mcpHost{health: true, configured: twoMCPServers()}
	c, _ := startMCPConversation(t, h)
	c.say("/mcp")
	c.awaitMCP("docs")
	c.press(tui.Key{Rune: 'p'})
	callosumReceive(t, h.probes, "probe")
	c.press(tui.Key{Name: "esc"})
	if got := callosumReceive(t, h.stopped, "stopped probe"); got != "docs" {
		t.Errorf("stopped %q", got)
	}
	if v := c.view(); strings.Contains(v.transcript, "MCP server") {
		t.Errorf("closing the panel reported a failure:\n%s", v.transcript)
	}
}

func TestCallosumMCPExplainsWhyThereIsNoList(t *testing.T) {
	for name, tc := range map[string]struct {
		health bool
		want   string
	}{
		"older host": {false, "too old to list or probe"},
		"no servers": {true, "No enabled MCP servers are configured"},
	} {
		t.Run(name, func(t *testing.T) {
			h := &mcpHost{health: tc.health}
			c, _ := startMCPConversation(t, h)
			c.say("/mcp")
			c.await("the reason", func(v shownView) bool {
				return strings.Contains(strings.Join(strings.Fields(v.transcript), " "), tc.want)
			})
			if rows, _ := c.mcpPanel(); rows != "" {
				t.Errorf("an empty panel opened:\n%s", rows)
			}
			if !tc.health && len(h.lists) != 0 {
				t.Error("asked a host that does not offer the listing")
			}
		})
	}
}

func TestMCPProbeStatusTellsOutcomesApart(t *testing.T) {
	at := time.Date(2027, 1, 1, 9, 30, 0, 0, time.Local)
	for _, tc := range []struct {
		probe client.MCPProbe
		state tui.MCPState
		want  string
	}{
		{client.MCPProbe{Status: client.MCPProbeOK, Tools: []string{"a"}, Incomplete: true, Reason: "too many"}, tui.MCPConnected, "09:30 answered, 1 tool, list incomplete: too many"},
		{client.MCPProbe{Status: client.MCPProbeLoginRequired, Reason: "sign in"}, tui.MCPNeedsLogin, "09:30 sign in"},
		{client.MCPProbe{Status: client.MCPProbeHeaderRejected}, tui.MCPFailed, "09:30 header rejected"},
		{client.MCPProbe{Status: client.MCPProbeTimedOut}, tui.MCPFailed, "09:30 timed out"},
		{client.MCPProbe{Status: client.MCPProbeUnusable}, tui.MCPFailed, "09:30 unusable"},
		{client.MCPProbe{Status: client.MCPProbeFailed, Reason: "no\x1b[2J"}, tui.MCPFailed, "09:30 failed: " + cleanLine("no\x1b[2J")},
	} {
		tc.probe.CheckedAt = at
		if state, got := mcpProbeStatus(tc.probe); state != tc.state || got != tc.want {
			t.Errorf("%s = %v %q, want %v %q", tc.probe.Status, state, got, tc.state, tc.want)
		}
	}
}

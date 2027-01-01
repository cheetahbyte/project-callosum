//go:build darwin || linux

package runtime_test

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const axonSecret = "synthetic-axon-secret"

func axonMCPHome(t *testing.T, servers map[string]any) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".axon")
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err == nil {
		err = os.Mkdir(root, 0o700)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(root, "mcp.json"), data, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func axonStdio(log string) map[string]any {
	return map[string]any{"command": os.Args[0], "env": map[string]string{
		mcptest.ModeEnv: mcptest.ModeDefault, mcptest.LogEnv: log, "FIXTURE_KEY": axonSecret,
	}}
}

func axonHTTP(t *testing.T, called *atomic.Int32) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+axonSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		result := `{"tools":[{"name":"ask","inputSchema":{"type":"object"}}]}`
		switch m.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-06-18"}`
		case "tools/list":
		case "tools/call":
			called.Add(1)
			result = `{"content":[{"type":"text","text":"over http"}]}`
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, result)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestAxonServersWorkOnlyInTurnsThatNameTheirHome(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	log := filepath.Join(t.TempDir(), "server.log")
	var called atomic.Int32
	url := axonHTTP(t, &called)
	home := axonMCPHome(t, map[string]any{
		"local":  axonStdio(log),
		"header": map[string]any{"url": url, "headers": map[string]string{"Authorization": "Bearer " + axonSecret}},
		"signed": map[string]any{"url": url},
		"broken": map[string]any{"url": url, "headers": map[string]string{"X-Key": "${FIXTURE_KEY}"}},
	})
	auth := fmt.Sprintf(`{"signed":{"url":%q,"access":%q}}`, url, axonSecret)
	if err := os.WriteFile(filepath.Join(home, "mcp-auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	g := newScripted(t, func(n int, req wire.Request) string {
		if offered := slices.Contains(toolNames(req), "mcp_call"); offered != (n < 4) {
			t.Errorf("request %d offers MCP: %v", n, offered)
		}
		switch n {
		case 0, 2:
			return calls(callBlock("names", "mcp_list", `{}`),
				callBlock("local", "mcp_call", `{"server":"local","tool":"echo","arguments":{"text":"over stdio"}}`),
				callBlock("header", "mcp_call", `{"server":"header","tool":"ask"}`),
				callBlock("signed", "mcp_call", `{"server":"signed","tool":"ask"}`),
				callBlock("broken", "mcp_call", `{"server":"broken","tool":"ask"}`))
		case 1, 3:
			for id, want := range map[string]string{
				"names": `["broken","header","local","signed"]`, "local": "over stdio", "header": "over http", "signed": "over http", "broken": `"status":"unavailable"`,
			} {
				if got := resultOf(req, id); !strings.Contains(got, want) {
					t.Errorf("%s = %q, want %q", id, got, want)
				}
			}
		}
		return answer("done")
	})
	var seen events
	req := runtime.Request{Model: g.model(), Prompt: "use them", AxonMCP: home, Retain: true}
	if res, err := rt.Run(deadline(t), req, seen.observe); err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run = %+v, %v", res, err)
	}
	if got := seen.of(runtime.EventMCPUnavailable); len(got) != 1 || got[0].MCP.Name != "broken" || got[0].Reason == "" {
		t.Errorf("unavailable = %+v", got)
	}
	if got := seen.of(runtime.EventMCPAttached); len(got) != 3 {
		t.Errorf("attached = %+v", got)
	}
	req.Conversation, req.NextTurn = seen.accepted(t).ConversationID, true
	if _, err := rt.Run(deadline(t), req, nil); err != nil {
		t.Fatal(err)
	}
	req.AxonMCP = ""
	if _, err := rt.Run(deadline(t), req, nil); err != nil {
		t.Fatal(err)
	}
	if called.Load() != 4 || strings.Count(readMCPLog(t, log), "call:echo") != 2 {
		t.Errorf("HTTP calls = %d, log = %q", called.Load(), readMCPLog(t, log))
	}
	for _, e := range seen.all {
		if data, _ := json.Marshal(e); strings.Contains(string(data), axonSecret) {
			t.Errorf("event %s holds a credential", e.Kind)
		}
	}
	err := filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := os.Open(path) //nolint:gosec // G304: the test owns the data directory.
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(f)
		if strings.Contains(string(data), axonSecret) {
			t.Errorf("%s holds a credential", filepath.Base(path))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAxonServersAreRefusedOutsideOrdinaryLocalTurns(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	home := axonMCPHome(t, nil)
	g := newScripted(t, func(int, wire.Request) string {
		t.Error("a refused turn reached the model")
		return answer("no")
	})
	for name, change := range map[string]func(*runtime.Request){
		"relative home": func(r *runtime.Request) { r.AxonMCP = "axon" },
		"ephemeral":     func(r *runtime.Request) { r.Ephemeral = true },
		"read-only":     func(r *runtime.Request) { r.ReadOnly = true },
		"computer":      func(r *runtime.Request) { r.Computer, r.ComputerWorkspace = "mini", "work" },
		"machine":       func(r *runtime.Request) { r.Machine = "mini/work" },
		"registered":    func(r *runtime.Request) { r.MCPServers = []string{"notes"} },
	} {
		req := runtime.Request{Model: g.model(), Prompt: "x", AxonMCP: home}
		change(&req)
		if _, err := rt.Run(deadline(t), req, nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAxonServersStayOutOfRemoteConversationsAndSideChats(t *testing.T) {
	h, _ := newPairedHost(t)
	id := h.connectNative(t, "target", t.TempDir(), nil)
	log := filepath.Join(t.TempDir(), "server.log")
	home := axonMCPHome(t, map[string]any{"local": axonStdio(log)})
	g := lifeNewGate()
	step := lifeStep(g)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if slices.Contains(toolNames(req), "mcp_call") {
			t.Error("the model was offered Axon's MCP servers")
		}
		return step(n, req)
	})
	start := func(req runtime.Request) *events {
		t.Helper()
		var seen events
		req.Model = gateway.model()
		if _, err := h.rt.Run(deadline(t), req, seen.observe); err != nil {
			t.Fatal(err)
		}
		return &seen
	}
	remote := start(runtime.Request{Prompt: "work there", Machine: id + "/" + remoteWorkspace}).accepted(t)
	next := start(runtime.Request{Prompt: "go on", Conversation: remote.ConversationID, NextTurn: true, AxonMCP: home})
	if got := next.of(runtime.EventMCPUnavailable); len(got) != 1 {
		t.Errorf("unavailable = %+v, want one reason", got)
	}
	run := lifeStart(t, h.rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	parent := run.seen.accepted(t)
	side := start(runtime.Request{Prompt: "aside", Conversation: parent.ConversationID, FollowUpDuring: parent.RunID}).accepted(t)
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
	start(runtime.Request{Prompt: "more", Conversation: side.ConversationID, NextTurn: true, AxonMCP: home})
	if got := readMCPLog(t, log); got != "" {
		t.Errorf("the server was started: %q", got)
	}
}

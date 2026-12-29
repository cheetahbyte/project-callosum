//go:build darwin || linux

package runtime_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func urlServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &m)
		result := map[string]string{
			"initialize": `{"protocolVersion":"2025-06-18"}`,
			"tools/list": `{"tools":[{"name":"lookup"}]}`,
			"tools/call": `{"content":[{"type":"text","text":"looked up"}]}`,
		}[m.Method]
		if result == "" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if m.Method == "tools/call" {
			calls.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(m.ID)+`,"result":`+result+`}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestURLIntegrationFromBytesIsAssignedAndCalledInChat(t *testing.T) {
	var called atomic.Int32
	server := urlServer(t, &called)
	rt, workspace, dataDir := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	copies := func() []string {
		files, err := filepath.Glob(filepath.Join(dataDir, "integrations", "*"))
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	for _, bad := range []string{`{"name":"web"}`, `{"name":"web","url":"http://example.invalid"}`} {
		if _, err := rt.AddIntegrationDefinition(t.Context(), []byte(bad)); err == nil || strings.Contains(err.Error(), "example") {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	raw := []byte(`{"name":"web","url":"` + server.URL + `/mcp","headers":{"Authorization":"Bearer fixture-secret"}}`)
	if _, err := rt.AddIntegrationDefinition(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AddIntegrationDefinition(t.Context(), raw); err == nil {
		t.Fatal("added twice")
	}
	files := copies()
	if len(files) != 1 {
		t.Fatalf("copies %v", files)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("copy %v %v", info, err)
	}
	rt = runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	if view := chatIntegration(t, rt, "test", "web", ""); !slices.Equal(view.Tools, []string{"lookup"}) {
		t.Fatalf("tools %v", view.Tools)
	}
	chatIntegration(t, rt, "assign", "web", a.ID)
	g := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("call", mcp.ToolCall, `{"server":"web","tool":"lookup"}`))
		default:
			assertChatMCPReport(t, req, "call", "web", mcp.StatusOK, "looked up")
		}
		return answer("done")
	})
	var events []runtime.Event
	_, result, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "look it up", runtime.AgentRunOptions{Model: g.model(), Observe: func(e runtime.Event) { events = append(events, e) }})
	if err != nil || result.Outcome != inference.OutcomeCompleted || called.Load() != 1 {
		t.Fatalf("chat = %+v, %v, %d calls", result, err, called.Load())
	}
	shown, err := json.Marshal(events)
	if err != nil || strings.Contains(string(shown), "fixture-secret") || strings.Contains(string(shown), server.URL) {
		t.Fatalf("events %v", err)
	}
	chatIntegration(t, rt, "remove", "web", "")
	if left := copies(); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestCallosumPromptsNameTheAxonHomeOnSupportingHosts(t *testing.T) {
	for name, supported := range map[string]bool{"current host": true, "older host": false} {
		t.Run(name, func(t *testing.T) {
			h, c := startCallosumHost(t)
			if supported {
				c = reopenWithAxonMCP(t, h)
			}
			home := t.TempDir()
			config := `{"mcpServers":{"notes":{"command":"/notes","env":{"KEY":"synthetic-secret"}}}}`
			if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			s := newCallosumSession(t.Context(), c)
			defer func() { _ = s.Close() }()
			s.useAxonMCP(home)
			if err := s.Prompt(t.Context(), "hi", nil); err != nil {
				t.Fatal(err)
			}
			want := ""
			if supported {
				want = home
			} else if n := <-s.notes; n.Event == nil || !strings.Contains(n.Event.Text, "too old") {
				t.Errorf("notification = %+v", n)
			}
			if got := <-h.starts; got.AxonMCP != want {
				t.Errorf("start names %q, want %q", got.AxonMCP, want)
			}
		})
	}
}

func TestUnavailableAxonServerIsReportedOncePerSession(t *testing.T) {
	_, c := startCallosumHost(t)
	s := newCallosumSession(t.Context(), c)
	defer func() { _ = s.Close() }()
	for range 2 {
		r := callosumRun{send: s.send, settings: s.settings, mcpUnavailable: s.mcpUnavailable}
		r.diagnostic(&client.Diagnostic{Kind: "mcp_unavailable", Name: "old", Reason: "its transport is not supported"})
	}
	if n := <-s.notes; n.Event.Kind != core.EvNotice || !strings.Contains(n.Event.Text, `"old" is unavailable: its transport`) {
		t.Errorf("notice = %+v", n.Event)
	}
	if len(s.notes) != 0 {
		t.Error("the notice was repeated")
	}
}

func reopenWithAxonMCP(t *testing.T, h *callosumHost) *client.Client {
	t.Helper()
	h.axonMCP = true
	c, err := client.Open(t.Context(), client.Options{Socket: h.socket})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

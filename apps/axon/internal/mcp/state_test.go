package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// isolatedConfigRoot keeps local fixtures from reading the developer's shared MCP config.
func isolatedConfigRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("AXON_HOME", root)
	return root
}

func writeConfig(t *testing.T, root string, servers map[string]any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mcp.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAuthOf(t *testing.T) {
	root := isolatedConfigRoot(t)
	web := ServerConfig{Name: "a", URL: "http://127.0.0.1:1/mcp"}
	check := func(name string, c ServerConfig, want Auth) {
		t.Helper()
		if got, err := AuthOf(root, c); got != want || err != nil {
			t.Errorf("%s: AuthOf = %q, %v; want %q", name, got, err, want)
		}
	}
	check("stdio", ServerConfig{Name: "s", Command: "x"}, AuthNone)
	check("header", ServerConfig{Name: "h", URL: web.URL, Headers: map[string]string{"authorization": "Bearer x"}}, AuthHeader)
	check("nothing stored", web, AuthMissing)
	stored := `{"a":{"url":"http://127.0.0.1:1/mcp","access":"tok"}}`
	if err := os.WriteFile(filepath.Join(root, "mcp-auth.json"), []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	check("stored", web, AuthStored)
	check("stored for another URL", ServerConfig{Name: "a", URL: "http://127.0.0.1:2/mcp"}, AuthMissing)
	if err := os.WriteFile(filepath.Join(root, "mcp-auth.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := AuthOf(root, web); got != AuthUnreadable || err == nil {
		t.Errorf("unreadable: AuthOf = %q, %v", got, err)
	}
}

func TestLoadConfigSkipsDisabledEntries(t *testing.T) {
	root := isolatedConfigRoot(t)
	writeConfig(t, root, map[string]any{
		"on":      map[string]any{"command": "x"},
		"off":     map[string]any{"url": "http://h/p", "enabled": false},
		"off-bad": map[string]any{"enabled": false},
		"bad":     map[string]any{},
	})
	on, warnings := LoadConfig(root)
	if len(on) != 1 || on[0].Name != "on" {
		t.Errorf("LoadConfig = %+v", on)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings = %v", warnings)
	}
}

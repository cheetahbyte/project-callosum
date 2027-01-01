package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func configRoots(t *testing.T) (shared, root string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	shared, root = filepath.Join(home, ".agents"), filepath.Join(home, ".axon")
	t.Setenv("AXON_HOME", root)
	for _, dir := range []string{shared, root} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return shared, root
}

func TestConfigMergesSharedServers(t *testing.T) {
	shared, root := configRoots(t)
	t.Setenv("MCP_TEST_TOKEN", "shared-token")
	writeConfig(t, shared, map[string]any{
		"shared":     map[string]any{"url": "http://127.0.0.1/shared", "headers": map[string]string{"Authorization": "${MCP_TEST_TOKEN}"}},
		"overridden": map[string]any{"command": "shared-command", "env": map[string]string{"SHARED": "yes"}, "exposure": "direct"},
		"disabled":   map[string]any{"command": "shared-command"},
		"reenabled":  map[string]any{"command": "shared-command", "enabled": false},
	})
	writeConfig(t, root, map[string]any{
		"local":      map[string]any{"command": "local-command"},
		"overridden": map[string]any{"command": "override-command"},
		"disabled":   map[string]any{"command": "disabled-command", "enabled": false},
		"reenabled":  map[string]any{"command": "enabled-command"},
	})
	servers, warnings := LoadConfig(root)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	var names []string
	for _, server := range servers {
		names = append(names, server.Name)
	}
	if want := []string{"local", "overridden", "reenabled", "shared"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("servers = %v, want %v", names, want)
	}
	if s := servers[1]; s.Command != "override-command" || len(s.Env) != 0 || s.Exposure != Codemode {
		t.Errorf("root entry did not replace the entire shared entry: %+v", s)
	}
	if s := servers[2]; s.Command != "enabled-command" || s.Disabled {
		t.Errorf("root entry did not reenable shared server: %+v", s)
	}
	if s := servers[3]; s.URL != "http://127.0.0.1/shared" || s.Headers["Authorization"] != "shared-token" {
		t.Errorf("shared server = %+v", s)
	}
	all, warnings := LoadAll(root)
	if len(warnings) != 0 || len(all) != 5 || all[0].Name != "disabled" || !all[0].Disabled || all[0].Command != "disabled-command" {
		t.Fatalf("LoadAll = %+v, warnings = %v", all, warnings)
	}
}

func TestConfigMissingAndInvalidSources(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, broken := range []string{"shared", "root"} {
		for _, kind := range []string{"missing", "malformed", "unreadable"} {
			t.Run(broken+"/"+kind, func(t *testing.T) {
				shared, root := configRoots(t)
				bad, good := shared, root
				if broken == "root" {
					bad, good = root, shared
				}
				writeConfig(t, good, map[string]any{"good": map[string]any{"command": "good-command"}})
				path := filepath.Join(bad, "mcp.json")
				switch kind {
				case "malformed":
					writeFile(t, bad, "{")
				case "unreadable":
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				servers, warnings := LoadConfig(root)
				if len(servers) != 1 || servers[0].Name != "good" {
					t.Fatalf("servers = %+v, warnings = %v", servers, warnings)
				}
				if kind == "missing" {
					if len(warnings) != 0 {
						t.Fatalf("missing file: warnings = %v", warnings)
					}
				} else if len(warnings) != 1 || !strings.Contains(warnings[0], path) {
					t.Fatalf("warnings = %v, want one warning naming %s", warnings, path)
				}
			})
		}
	}
}

func TestConfigInvalidOverrideDoesNotRestoreSharedServer(t *testing.T) {
	shared, root := configRoots(t)
	writeConfig(t, shared, map[string]any{
		"invalid":  map[string]any{"command": "shared-command"},
		"disabled": map[string]any{"command": "shared-command"},
	})
	writeConfig(t, root, map[string]any{
		"invalid":  "not an object",
		"disabled": map[string]any{"enabled": false},
	})
	servers, warnings := LoadConfig(root)
	if len(servers) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], `"invalid"`) {
		t.Fatalf("servers = %+v, warnings = %v", servers, warnings)
	}
}

func TestConfigReadsSharedFileOnce(t *testing.T) {
	shared, root := configRoots(t)
	writeFile(t, shared, "{")
	link := filepath.Join(root, "linked")
	if err := os.Symlink(shared, link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{shared, link} {
		_, warnings := LoadConfig(dir)
		if len(warnings) != 1 {
			t.Errorf("LoadConfig(%q): warnings = %v, want one", dir, warnings)
		}
	}
}

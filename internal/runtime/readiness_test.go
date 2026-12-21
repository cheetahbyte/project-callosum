package runtime_test

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestReadinessReportsAllMissingSomaSettingsWithoutCreatingHistory(t *testing.T) {
	data := filepath.Join(t.TempDir(), "not-created")
	rt := runtime.New(runtime.Options{DataDir: data, Workspace: t.TempDir(), Environment: func(string) string { return " \t" }})
	if got := encode(t, rt.ReadReadiness()); got != `{"version":1,"configured":false,"missing":["SOMA_URL","SOMA_TOKEN","SOMA_UPSTREAM","SOMA_MODEL"],"model":"","upstream":""}` {
		t.Errorf("readiness = %s", got)
	}
	if _, err := os.Stat(data); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("readiness touched the data directory: %v", err)
	}
}

func TestReadinessResolvesNewExecutionSettingsOffline(t *testing.T) {
	transport := http.DefaultTransport
	http.DefaultTransport = offlineReadinessTransport{t}
	t.Cleanup(func() { http.DefaultTransport = transport })

	data, workspace := t.TempDir(), t.TempDir()
	settingsWrite(t, filepath.Join(data, "config.toml"), `endpoint = "https://soma.invalid"
upstream = "user-upstream"
model = "user-model"
effort = "high"
`)
	env := map[string]string{"SOMA_TOKEN": "synthetic-token"}
	rt := runtime.New(runtime.Options{DataDir: data, Workspace: workspace, Environment: func(key string) string { return env[key] }})
	if got := encode(t, rt.ReadReadiness()); got != `{"version":1,"configured":true,"missing":[],"model":"user-model","upstream":"user-upstream"}` {
		t.Errorf("user settings: readiness = %s", got)
	}
	settingsWrite(t, filepath.Join(workspace, ".callosum", "config.toml"), `model = "org/project-model"`)
	if got := encode(t, rt.ReadReadiness()); got != `{"version":1,"configured":true,"missing":[],"model":"org/project-model","upstream":"user-upstream"}` {
		t.Errorf("project settings: readiness = %s", got)
	}
	env["SOMA_UPSTREAM"], env["SOMA_MODEL"] = "env-upstream", " env-model "
	if got := encode(t, rt.ReadReadiness()); got != `{"version":1,"configured":true,"missing":[],"model":"env-model","upstream":"env-upstream"}` {
		t.Errorf("environment settings: readiness = %s", got)
	}
}

func TestReadinessRejectsTargetsTheRuntimeCannotUse(t *testing.T) {
	for _, tc := range []struct{ name, endpoint, token string }{
		{"non-loopback HTTP", "http://soma.invalid", "synthetic-token"},
		{"endpoint with credentials", "https://synthetic:credential@soma.invalid", "synthetic-token"},
		{"endpoint with query", "https://soma.invalid?key=synthetic-secret", "synthetic-token"},
		{"unexpanded token", "https://soma.invalid", "$synthetic-token"},
		{"token with whitespace", "https://soma.invalid", " synthetic-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				"SOMA_URL": tc.endpoint, "SOMA_TOKEN": tc.token, "SOMA_MODEL": "model", "SOMA_UPSTREAM": "upstream",
			}
			rt := runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir(), Environment: func(key string) string { return env[key] }})
			if got := encode(t, rt.ReadReadiness()); got != `{"version":1,"configured":false,"missing":[],"model":"model","upstream":"upstream"}` {
				t.Errorf("readiness = %s", got)
			}
		})
	}
}

type offlineReadinessTransport struct{ t *testing.T }

func (tr offlineReadinessTransport) RoundTrip(*http.Request) (*http.Response, error) {
	tr.t.Error("readiness attempted an HTTP request")
	return nil, errors.New("synthetic test blocks HTTP")
}

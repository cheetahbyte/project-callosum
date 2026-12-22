//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

const usageRequest = `{"version":1,"op":"usage"}`

func TestProviderUsageCLIReturnsOneVersionedResult(t *testing.T) {
	srv, want, calls := usageGateway(t, "fixture-local-token", "codex", 0)
	ws := t.TempDir()
	env := []string{"CALLOSUM_HOME=" + t.TempDir(), "SOMA_URL=" + srv.URL, "SOMA_TOKEN=fixture-local-token"}
	out, diag, code := runChild(t, ws, env, "usage", "--json")
	if code != 0 || diag != "" || out != want+"\n" || calls.Load() != 1 {
		t.Fatalf("usage exited %d, stdout %q, stderr %q, requests %d", code, out, diag, calls.Load())
	}
	out, diag, code = runChild(t, ws, env, "usage", "unexpected")
	if code == 0 || out != "" || diag == "" || calls.Load() != 1 {
		t.Fatal("an invalid usage invocation should fail without requesting usage or emitting a result")
	}
}

func TestProviderUsageCLILookupFailureIsAResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private "+r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	env := []string{"CALLOSUM_HOME=" + t.TempDir(), "SOMA_URL=" + srv.URL, "SOMA_TOKEN=fixture-local-token"}
	out, diag, code := runChild(t, t.TempDir(), env, "usage", "--json")
	if code != 0 || diag != "" || out != `{"version":1,"windows":[],"error":"Soma rejected the credential; check the Soma token or connect Soma again"}`+"\n" {
		t.Fatal("expected one sanitized failed-lookup result and exit zero")
	}
}

func TestProviderUsageBridgeUsesDurableHostAndHasNoRemoteRoute(t *testing.T) {
	ws, home := t.TempDir(), usageHome(t)
	hostSoma, want, hostCalls := usageGateway(t, "fixture-host-token", "claude-code", 75)
	localSoma, _, localCalls := usageGateway(t, "fixture-local-token", "codex", 0)
	hostEnv := []string{"CALLOSUM_HOME=" + home, "SOMA_URL=" + hostSoma.URL, "SOMA_TOKEN=fixture-host-token"}
	localEnv := []string{"CALLOSUM_HOME=" + home, "SOMA_URL=" + localSoma.URL, "SOMA_TOKEN=fixture-local-token"}
	host := spawn(t, ws, hostEnv, "host", "serve", "--listen", "127.0.0.1:0")
	defer func() {
		if host.cmd.ProcessState == nil {
			stopHost(t, host)
		}
	}()
	address := host.await(t, "host remote serving https://")
	base := field(t, address, "https://")
	line := bridgeOne(t, ws, localEnv, usageRequest)
	if line.raw != `{"version":1,"usage":`+want+`}` {
		t.Fatalf("unexpected bridge result %s", line.raw)
	}
	bridgeRefused(t, ws, localEnv, `{"version":1,"op":"usage","model":"unexpected"}`, wire.CodeInvalidRequest)
	assertNoRemoteUsage(t, ws, "https://"+base, hostEnv)
	stopHost(t, host)
	bridgeRefused(t, ws, localEnv, usageRequest, codeUnavailable)
	if hostCalls.Load() != 1 || localCalls.Load() != 0 {
		t.Fatalf("wanted one host Soma request and no local fallback, got %d and %d", hostCalls.Load(), localCalls.Load())
	}
}

func TestProviderUsageBridgeSanitizesSocketRefusal(t *testing.T) {
	ws, home := t.TempDir(), usageHome(t)
	t.Setenv("CALLOSUM_HOME", home)
	t.Chdir(ws)
	path, err := socketPath(hostRuntime(), "")
	if err != nil {
		t.Fatal(err)
	}
	if mkdirErr := os.Mkdir(filepath.Dir(path), 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/usage" {
			t.Error("wanted only the socket usage read")
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprint(w, `{"error":{"code":"private-code","message":"private diagnostic"}}`)
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	lines, code := bridge(t, ws, []string{"CALLOSUM_HOME=" + home}, usageRequest)
	if code != 1 || len(lines) != 1 || lines[0].Version != 1 || lines[0].Error == nil || lines[0].Error.Code != wire.CodeInternal || strings.Contains(rawLines(lines), "private") {
		t.Fatal("expected a standard sanitized bridge transport refusal")
	}
}

func assertNoRemoteUsage(t *testing.T, ws, base string, env []string) {
	t.Helper()
	out, diag, code := runChild(t, ws, env, "host", "pair", "usage-fixture")
	if code != 0 {
		t.Fatalf("pair exited %d: %s", code, diag)
	}
	var enrollment remote.Enrollment
	if err := json.Unmarshal([]byte(out), &enrollment); err != nil {
		t.Fatal("invalid fixture enrollment")
	}
	c, err := enrollment.HTTPClient()
	if err != nil {
		t.Fatal("could not configure paired fixture client")
	}
	defer c.CloseIdleConnections()
	for _, tc := range []struct {
		path string
		code int
	}{{"/v1/host", http.StatusOK}, {"/v1/usage", http.StatusNotFound}} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != tc.code {
			t.Fatalf("paired GET %s returned %d, want %d", tc.path, res.StatusCode, tc.code)
		}
	}
}

func usageGateway(t *testing.T, token, api string, used int) (*httptest.Server, string, *atomic.Int32) {
	t.Helper()
	now := time.Now().Unix()
	window := fmt.Sprintf(`{"api":%q,"name":"primary","usedPercent":%d,"windowMinutes":300,"observedAt":%d,"resetsAt":%d}`, api, used, now, now+3600)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/limits" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Soma-Protocol") != "2" {
			t.Error("wanted only the authenticated Soma v2 limits read")
		}
		w.Header().Set("Soma-Protocol", "2")
		_, _ = fmt.Fprint(w, `{"limits":[`+window+`]}`)
	}))
	t.Cleanup(srv.Close)
	return srv, `{"version":1,"windows":[` + window + `]}`, &calls
}

func usageHome(t *testing.T) string {
	t.Helper()
	// Keep the default socket within the macOS sun_path limit, while respecting TMPDIR.
	dir, err := os.MkdirTemp("", "u") //nolint:usetesting // The longer t.TempDir names do not fit sun_path.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

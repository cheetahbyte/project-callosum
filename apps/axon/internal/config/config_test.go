package config

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestLoadSettingsReadsSubagentModelDefaults(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"defaultModel":"demo/main","defaultLeadModel":"demo/lead","defaultWorkerModel":"demo/worker"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, settings, err := LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.DefaultModel != "demo/main" || settings.DefaultLeadModel != "demo/lead" || settings.DefaultWorkerModel != "demo/worker" {
		t.Fatalf("model defaults: %+v", settings)
	}
}

func TestDiscoveryRecoversAcrossSomaRestart(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/upstreams" && attempts.Add(1) == 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.URL.Path == "/v1/info" {
			_ = json.NewEncoder(w).Encode(wire.Info{Models: []ModelInfo{{ID: "ready"}}})
			return
		}
		if attempts.Load() == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(wire.Error{Kind: "draining", Status: 503, Message: "restarting"})
			return
		}
		_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"local"}})
	}))
	defer srv.Close()
	cfg, err := Discover(t.Context(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cfg.Model("local/ready"); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryCancellationInterruptsRestartWait(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		// Longer than ordinary discovery allows, but within the restart budget.
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(wire.Error{Kind: "draining", Status: 503, Message: "restarting"})
		time.AfterFunc(50*time.Millisecond, cancel)
	}))
	defer srv.Close()
	if _, err := Discover(ctx, srv.URL, "token"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
}

func TestDiscoverAndLoad(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	put := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("models.json", "not even JSON")
	if _, err := Load(); !errors.Is(err, ErrNoConnection) {
		t.Fatalf("missing connection: %v", err)
	}
	model := ModelInfo{ID: "a/b", Input: []string{"text", "image"}, Thinking: []string{"low"}, ContextWindow: 98000, MaxOutput: 4096, InputPrice: 1.75, Effort: map[string]string{"low": "minimal"}}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version := strconv.Itoa(wire.Version)
		if r.Method != "GET" || r.Header.Get(wire.HeaderProtocol) != version || (r.Header.Get("Authorization") != "Bearer token-one" && r.Header.Get("Authorization") != "Bearer token-two") {
			http.Error(w, "bad request", 400)
			return
		}
		w.Header().Set(wire.HeaderProtocol, version)
		switch r.URL.Path {
		case "/prefix/v1/upstreams":
			_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"local"}})
		case "/prefix/v1/info":
			if r.URL.Query().Get("upstream") != "local" {
				http.Error(w, "bad upstream", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(wire.Info{Models: []ModelInfo{model}, HoldsConversation: true})
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	url := srv.URL + "/prefix/"
	cfg, err := Discover(t.Context(), url, "token-one")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Root != root || cfg.Config.Root == root || strings.Contains(cfg.Config.Root, "token-one") {
		t.Fatal("wrong cache scope")
	}
	pc, m, err := cfg.Model("local/a/b")
	if err != nil || pc.API != "soma" || pc.Upstream != "local" || !reflect.DeepEqual(m, model) {
		t.Fatalf("model: %+v, %v", m, err)
	}
	if _, _, err := cfg.Model("local/absent"); err == nil {
		t.Error("accepted missing model")
	}
	cat, ok := LoadCatalog(cfg.Config.Root, "local")
	if !ok || !cat.HoldsConversation {
		t.Error("lost conversation capability")
	}
	if _, err := Load(); !errors.Is(err, ErrNoConnection) {
		t.Error("discovery persisted credentials")
	}
	put("connection.json", "old contents")
	if err := SaveConnection(root, url, "token-two", "local/a/b"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(root, "connection.json"))
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("insecure connection file")
	}
	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Settings.DefaultModel != "local/a/b" || loaded.Config.Root == cfg.Config.Root {
		t.Fatal("wrong preference or credential scope")
	}
	put("settings.json", `{"defaultModel":"local/explicit"}`)
	loaded, err = Load()
	if err != nil || loaded.Settings.DefaultModel != "local/explicit" {
		t.Fatalf("settings precedence: %v", err)
	}
	srv2 := httptest.NewServer(handler)
	defer srv2.Close()
	other, err := Discover(t.Context(), srv2.URL+"/prefix", "token-one")
	if err != nil || other.Config.Root == cfg.Config.Root {
		t.Fatal("shared cache across URLs", err)
	}
}

func TestDiscoverValidatesAllNamesBeforeFetchingInfo(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/upstreams" {
			t.Error("started fetching before validation")
		}
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"ok", "../escape"}})
	}))
	defer srv.Close()
	if _, err := Discover(t.Context(), srv.URL, "secret"); err == nil {
		t.Fatal("accepted unsafe provider name")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("unexpected cache write", entries, err)
	}
}

func TestDiscoveryErrors(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "secret", http.StatusUnauthorized) }))
	defer srv.Close()
	for _, tc := range []struct{ url, token string }{{srv.URL, "secret"}, {srv.URL, "$secret"}, {srv.URL + "?secret", "ok"}} {
		_, err := Discover(t.Context(), tc.url, tc.token)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Error("expected credential-safe error")
		}
	}
}

func TestDiscoverUpstreamCatalogs(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	names := []string{"one", "two", "three", "four", "five"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.URL.Path == "/v1/upstreams" {
			_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: names})
			return
		}
		name := r.URL.Query().Get("upstream")
		_ = json.NewEncoder(w).Encode(wire.Info{Models: []ModelInfo{{ID: "model-" + name}}})
	}))
	defer srv.Close()
	cfg, err := Discover(t.Context(), srv.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		pc, m, err := cfg.Model(name + "/model-" + name)
		if err != nil || pc.Upstream != name || m.ID != "model-"+name {
			t.Errorf("%s: wrong catalog: %q, %q, %v", name, pc.Upstream, m.ID, err)
		}
	}
}

func TestLoadUsesDiscoveryCacheAndLoadFreshBypasses(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.URL.Path == "/v1/upstreams" {
			_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"local"}})
			return
		}
		_ = json.NewEncoder(w).Encode(wire.Info{Models: []ModelInfo{{ID: "m"}}})
	}))
	defer srv.Close()
	if err := SaveConnection(root, srv.URL, "tok", "local/m"); err != nil {
		t.Fatal(err)
	}
	first, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() == 0 {
		t.Fatal("expected initial Load to query server")
	}
	hitsBeforeSecond := hits.Load()
	second, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != hitsBeforeSecond {
		t.Fatalf("second Load hit server (%d -> %d)", hitsBeforeSecond, hits.Load())
	}
	if _, _, err := second.Model("local/m"); err != nil {
		t.Fatalf("cached model missing: %v", err)
	}
	cloned := first.Clone()
	if cloned == nil || cloned.Config == first.Config {
		t.Fatal("Clone did not return an independent copy")
	}
	if _, _, err := cloned.Model("local/m"); err != nil {
		t.Fatalf("cloned model missing: %v", err)
	}
	if _, err := LoadFresh(); err != nil {
		t.Fatal(err)
	}
	if hits.Load() <= hitsBeforeSecond {
		t.Fatal("LoadFresh did not bypass discovery cache")
	}
}

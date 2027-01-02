//go:build darwin || linux

package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	upd "github.com/cheetahbyte/project-callosum/internal/update"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

func TestInfoReportsVersionAndUpdates(t *testing.T) {
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": "v0.9.0",
			"html_url": "https://github.com/cheetahbyte/project-callosum/releases/tag/v0.9.0",
		})
	}))
	defer rel.Close()

	checker := upd.New(upd.Options{
		DataDir:  t.TempDir(),
		Current:  "0.3.1",
		Revision: "deadbeef",
		Endpoint: rel.URL,
		TTL:      time.Hour,
	})
	defer checker.Close()
	if _, err := checker.Check(t.Context()); err != nil {
		t.Fatalf("Check: %v", err)
	}

	hostSrv := serveHostWithOptions(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/host" {
			reply(t, w, wire.HostInfo{
				InstanceID:    "inst-1",
				Version:       "0.3.1",
				UpdatePending: true,
			})
			return
		}
		http.NotFound(w, r)
	}, checker)

	status, body := open(t.Context(), t, hostSrv, "/api/info")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	var got web.Info
	if err := json.NewDecoder(body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Version != "0.3.1" || got.Revision != "deadbeef" {
		t.Fatalf("unexpected version/revision: %+v", got)
	}
	if !got.UpdateAvailable || got.LatestVersion != "0.9.0" {
		t.Fatalf("expected UpdateAvailable=true LatestVersion=0.9.0, got %+v", got)
	}
	if got.ReleaseURL != "https://github.com/cheetahbyte/project-callosum/releases/tag/v0.9.0" {
		t.Fatalf("unexpected ReleaseURL: %q", got.ReleaseURL)
	}
	if !got.UpdatePending {
		t.Fatalf("expected UpdatePending=true, got %+v", got)
	}
}

func serveHostWithOptions(t *testing.T, handler http.HandlerFunc, checker *upd.Checker) *web.Server {
	t.Helper()
	sockPath := tempSocket(t, handler)
	c := client.New(sockPath)
	t.Cleanup(c.CloseIdleConnections)
	srv, err := web.Listen(t.Context(), web.Options{Address: "127.0.0.1:0", Source: c, UpdateChecker: checker})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(); _ = srv.Wait() })
	return srv
}

func TestRestartEndpointForwardsToHost(t *testing.T) {
	called := make(chan struct{}, 1)
	srv := serveHost(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/restart" {
			called <- struct{}{}
			reply(t, w, map[string]bool{"restarting": true})
			return
		}
		http.NotFound(w, r)
	})

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"/api/restart", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", srv.URL())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("host /v1/restart was not called")
	}
}

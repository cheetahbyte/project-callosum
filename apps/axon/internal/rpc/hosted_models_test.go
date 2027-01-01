package rpc

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestHostedScopedModelsKeepSavedOrderAcrossClients(t *testing.T) {
	sock, done, _ := startTestHub(t, time.Second, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	connect := func() *Client {
		c, err := DialUnix(ctx, sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if _, err := c.Hello(ctx); err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := connect(), connect()
	if _, err := a.SetScopedModels(ctx, []string{"demo/m2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetScopedModels(ctx, []string{"demo/m1", "demo/m2"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"demo/m2", "demo/m1"}
	catalog, err := b.ModelCatalog(ctx)
	if err != nil || !slices.Equal(catalog.Scoped, want) || !slices.Equal(catalog.Models, want) {
		t.Fatalf("peer catalog = %+v, %v; want order %v", catalog, err, want)
	}
	_, settings, err := config.LoadSettings()
	if err != nil || !slices.Equal(settings.EnabledModels, want) {
		t.Fatalf("saved enabledModels = %v, %v; want %v", settings.EnabledModels, err, want)
	}
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := awaitDriver(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestHostedModelRefreshLetsClientsSelectNewModels(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	rt := newDriverRuntime(t)
	root, original := rt.Config.Root, rt.Info
	var advertised atomic.Bool
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	soma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		switch r.URL.Path {
		case "/v1/upstreams":
			if advertised.Load() {
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"demo"}})
		case "/v1/info":
			models := []config.ModelInfo{original}
			if advertised.Load() {
				models = append(models, config.ModelInfo{ID: "new", ContextWindow: 16000, Thinking: []string{"off", "low"}})
			}
			_ = json.NewEncoder(w).Encode(wire.Info{Models: models})
		default:
			http.NotFound(w, r)
		}
	}))
	defer soma.Close()
	if err := config.SaveConnection(root, soma.URL, "test-token", rt.Model); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	rt.Config = cfg
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	hub, err := NewHub(ctx, HubOptions{open: func(context.Context, app.Options) (*sessionRuntime, error) { return rt, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- hub.Serve(ln) }()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(conn, conn)
	defer func() { _ = c.Close() }()
	if _, err := c.Hello(ctx); err != nil {
		t.Fatal(err)
	}
	advertised.Store(true)
	refreshed := make(chan error, 1)
	go func() { refreshed <- c.RefreshModels(ctx) }()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	awaitDriver(t, started)
	before, err := c.ModelCatalog(ctx)
	if err != nil || slices.Contains(before.Models, "demo/new") {
		t.Fatalf("catalog during refresh = %+v, %v", before, err)
	}
	close(release)
	if err := awaitDriver(t, refreshed); err != nil {
		t.Fatal(err)
	}
	after, err := c.ModelCatalog(ctx)
	if err != nil || after.Details["demo/new"].Window != 16000 {
		t.Fatalf("missing refreshed catalog metadata: %+v, %v", after, err)
	}
	chosen, err := c.SetModel(ctx, "demo/new")
	if err != nil || chosen.Model != "demo/new" || !slices.Equal(chosen.Levels, []string{"off", "low"}) {
		t.Fatalf("select refreshed model = %+v, %v", chosen, err)
	}
	if err := c.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := awaitDriver(t, done); err != nil {
		t.Fatal(err)
	}
}

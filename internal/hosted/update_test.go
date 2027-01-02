//go:build darwin || linux

package hosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/update"
)

func TestUpdateWaitsForJobAndClosesAdmission(t *testing.T) {
	ctx := testCtx(t)
	path := filepath.Join(shortDir(t), "h.sock")
	h := serveHost(t, path, hosted.Options{Runtime: jobRuntime(t.TempDir(), t.TempDir())})
	c := client.New(path)
	defer c.CloseIdleConnections()
	initial, err := c.Host(ctx)
	if err != nil || initial.Version == "" || initial.UpdatePending {
		t.Fatal(initial, err)
	}
	gate := filepath.Join(t.TempDir(), "finish")
	request := wire.StartJobRequest{RequestID: "before", Command: jobCommand("check", gate)}
	started, err := c.StartJob(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if h.host.PrepareUpdate(true) {
		t.Fatal("restart allowed during job")
	}
	busy, err := c.Host(ctx)
	if err != nil || !busy.UpdatePending || busy.InstanceID != initial.InstanceID {
		t.Fatal(busy, err)
	}
	if h.host.PrepareUpdate(false) {
		t.Fatal("restart without replacement")
	}
	if info, readErr := c.Host(ctx); readErr != nil || info.UpdatePending {
		t.Fatal(info, readErr)
	}
	if err = os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	waitJob(ctx, t, c, started.Job.ID, func(j wire.Job) bool { return j.State == "exited" })
	for !h.host.PrepareUpdate(true) {
		if ctx.Err() != nil {
			t.Fatal("still pending after job exited")
		}
		time.Sleep(time.Millisecond)
	}
	request.RequestID = "after"
	if _, startErr := c.StartJob(ctx, request); !client.IsCode(startErr, wire.CodeShuttingDown) {
		t.Fatal("job admitted during restart", startErr)
	}
	if _, startErr := c.Start(ctx, wire.StartRequest{RequestID: "another", Prompt: "hello"}); !client.IsCode(startErr, wire.CodeShuttingDown) {
		t.Fatal("run admitted during restart", startErr)
	}
}

func TestHostInfoReportsAvailableUpdate(t *testing.T) {
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": "v9.9.9",
			"html_url": "https://github.com/cheetahbyte/project-callosum/releases/tag/v9.9.9",
		})
	}))
	defer rel.Close()

	checker := update.New(update.Options{
		DataDir:  t.TempDir(),
		Current:  "0.3.1",
		Endpoint: rel.URL,
		TTL:      time.Hour,
	})
	defer checker.Close()
	if _, err := checker.Check(t.Context()); err != nil {
		t.Fatalf("Check: %v", err)
	}

	ctx := testCtx(t)
	path := filepath.Join(shortDir(t), "h.sock")
	serveHost(t, path, hosted.Options{Runtime: jobRuntime(t.TempDir(), t.TempDir()), UpdateChecker: checker})
	c := client.New(path)
	defer c.CloseIdleConnections()

	info, err := c.Host(ctx)
	if err != nil {
		t.Fatalf("Host: %v", err)
	}
	if !info.UpdateAvailable || info.LatestVersion != "9.9.9" || info.ReleaseURL != "https://github.com/cheetahbyte/project-callosum/releases/tag/v9.9.9" {
		t.Fatalf("unexpected HostInfo: %+v", info)
	}
}

func TestRestartEndpointRejectsBusyAndTriggersWhenIdle(t *testing.T) {
	ctx := testCtx(t)
	restarted := make(chan struct{}, 1)
	path := filepath.Join(shortDir(t), "h.sock")
	serveHost(t, path, hosted.Options{
		Runtime:   jobRuntime(t.TempDir(), t.TempDir()),
		OnRestart: func() { restarted <- struct{}{} },
	})
	c := client.New(path)
	defer c.CloseIdleConnections()

	gate := filepath.Join(t.TempDir(), "finish")
	started, err := c.StartJob(ctx, wire.StartJobRequest{RequestID: "busy-job", Command: jobCommand("check", gate)})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Restart(ctx); !client.IsCode(err, wire.CodeBusy) {
		t.Fatalf("expected CodeBusy while job runs, got %v", err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitJob(ctx, t, c, started.Job.ID, func(j wire.Job) bool { return j.State == "exited" })
	if err := c.Restart(ctx); err != nil {
		t.Fatalf("Restart when idle: %v", err)
	}
	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("OnRestart was not called")
	}
}

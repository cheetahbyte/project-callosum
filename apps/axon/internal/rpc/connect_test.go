package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/background"
	"github.com/cheetahbyte/axon/internal/core"
)

// A terminal in the hosting process joins through Connect while other
// clients use the socket; both observe the same session and its work.
func TestHubConnectJoinsBesideSocketClientsAndReportsWork(t *testing.T) {
	release := make(chan struct{})
	sock, done, hub := startTestHub(t, time.Minute, func(ctx context.Context, sink core.Sink, q core.QueuedMessage) error {
		sink.Emit(core.Event{Kind: core.EvDelivered, Queued: &q})
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	local, err := hub.Connect()
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = local.Close() }()
	if _, err := local.HelloWith(t.Context(), "tui", "Terminal"); err != nil {
		t.Fatalf("local hello: %v", err)
	}
	remote, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatalf("DialUnix: %v", err)
	}
	defer func() { _ = remote.Close() }()
	h, err := remote.HelloWith(t.Context(), "cortex", "Cortex")
	if err != nil {
		t.Fatalf("remote hello: %v", err)
	}
	if len(h.Clients) != 2 {
		t.Fatalf("clients %+v, want the in-process terminal and the socket client", h.Clients)
	}
	if w := hub.Work(); w.Busy() {
		t.Fatalf("idle hub reports work %+v", w)
	}

	if _, err := remote.Prompt(t.Context(), "work", nil); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	waitNote(t, local.Notifications(), func(n Notification) bool { return n.Type == "operation_started" })
	if w := hub.Work(); !w.Running || !w.Busy() {
		t.Fatalf("work %+v during an operation, want running", w)
	}
	close(release)
	waitNote(t, local.Notifications(), func(n Notification) bool { return n.Type == "operation_finished" })
	if w := hub.Work(); w.Busy() {
		t.Fatalf("work %+v after the operation, want none", w)
	}

	if err := remote.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("hub: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hub did not stop")
	}
	if _, err := hub.Connect(); err == nil {
		t.Fatal("Connect succeeded after the hub stopped")
	}
}

// serveJobsHub serves a hub with real background jobs and no socket.
func serveJobsHub(t *testing.T, grace time.Duration) (*Hub, *background.Manager, <-chan error) {
	t.Helper()
	rt := newDriverRuntime(t)
	open := func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		rt.Jobs = background.New(background.Options{Cwd: t.TempDir(), Blobs: rt.Log.Blobs(), OnChange: o.OnJobChange})
		return rt, nil
	}
	h, err := NewHub(t.Context(), HubOptions{GracePeriod: grace, open: open})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Jobs.Close)
	done := make(chan error, 1)
	go func() { done <- h.Serve(nil) }()
	return h, rt.Jobs, done
}

func stillServing(t *testing.T, done <-chan error, why string) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("hub stopped %s: %v", why, err)
	case <-time.After(200 * time.Millisecond):
	}
}

func stopsSoon(t *testing.T, done <-chan error, why string) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("hub stopped %s: %v", why, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("hub kept serving %s", why)
	}
}

// A background command outlives its operation and its clients, so the grace
// period must not end the session under it. Its end wakes the hub, which
// then starts the grace period again.
func TestHubGraceWaitsForBackgroundCommands(t *testing.T) {
	h, jobs, done := serveJobsHub(t, 50*time.Millisecond)
	job, err := jobs.Start(core.JobSpec{Command: "exec sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	if w := h.Work(); w.Jobs != 1 {
		t.Fatalf("work %+v, want the background command", w)
	}
	stillServing(t, done, "while a background command ran")
	if !jobs.Kill(job.ID) {
		t.Fatal("job did not stop")
	}
	stopsSoon(t, done, "after its last background command ended")
}

// Release ends the session only once no client and no work remain, decided
// on the hub's loop, and never before.
func TestHubReleaseEndsWhenClientsAndWorkAreGone(t *testing.T) {
	h, jobs, done := serveJobsHub(t, time.Hour)
	c, err := h.Connect()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.HelloWith(t.Context(), "tui", "Terminal"); err != nil {
		t.Fatal(err)
	}
	job, err := jobs.Start(core.JobSpec{Command: "exec sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	h.Release()
	h.Release()
	stillServing(t, done, "with a client and a background command")
	_ = c.Close()
	stillServing(t, done, "with a background command")
	if !jobs.Kill(job.ID) {
		t.Fatal("job did not stop")
	}
	stopsSoon(t, done, "released with no client and no work")
}

func TestHubReleaseOfAnIdleHubEndsIt(t *testing.T) {
	h, _, done := serveJobsHub(t, time.Hour)
	h.Release()
	stopsSoon(t, done, "released while idle")
}

func TestWorkBusyCountsJobsAndAgents(t *testing.T) {
	for _, w := range []Work{{Running: true}, {Jobs: 1}, {Agents: 2}} {
		if !w.Busy() {
			t.Errorf("%+v is not busy", w)
		}
	}
	if (Work{}).Busy() {
		t.Error("no work is busy")
	}
}

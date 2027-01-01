package rpc

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

func startTestHub(t *testing.T, grace time.Duration, runFn func(context.Context, core.Sink, core.QueuedMessage) error) (sockPath string, done <-chan error, hub *Hub) {
	t.Helper()
	rt := newDriverRuntime(t)
	var sink core.Sink
	open := func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		sink = o.Sink
		rt.run = func(ctx context.Context, q core.QueuedMessage) error {
			if runFn != nil {
				return runFn(ctx, sink, q)
			}
			sink.Emit(core.Event{Kind: core.EvDelivered, Queued: &q})
			sink.Emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "hello back"}})
			sink.Emit(core.Event{Kind: core.EvAssistant, Message: &core.Message{
				Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "hello back"}},
			}})
			return nil
		}
		return rt, nil
	}
	h, err := NewHub(t.Context(), HubOptions{GracePeriod: grace, open: open})
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	// Use /tmp-backed short path so macOS sun_path (104 bytes) never overflows.
	dir, err := os.MkdirTemp("/tmp", "axh-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath = filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen unix: %v", err)
	}
	ch := make(chan error, 1)
	go func() { ch <- h.Serve(ln) }()
	return sockPath, ch, h
}

func waitNote(t *testing.T, ch <-chan Notification, pred func(Notification) bool) Notification {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case n, ok := <-ch:
			if !ok {
				t.Fatal("notifications closed before expected notification")
			}
			if pred(n) {
				return n
			}
		case <-deadline:
			t.Fatal("timed out waiting for notification")
		}
	}
}

func TestHubDualWatchAndPrompt(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	sock, done, _ := startTestHub(t, 2*time.Second, nil)

	c1, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatalf("DialUnix c1: %v", err)
	}
	defer func() { _ = c1.Close() }()
	h1, err := c1.HelloWith(t.Context(), "tui", "Terminal")
	if err != nil {
		t.Fatalf("c1 HelloWith: %v", err)
	}
	if h1.ClientID == "" || len(h1.Clients) != 1 || h1.Clients[0].Kind != "tui" {
		t.Fatalf("unexpected h1 clients: id=%q clients=%+v", h1.ClientID, h1.Clients)
	}

	c2, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatalf("DialUnix c2: %v", err)
	}
	defer func() { _ = c2.Close() }()
	h2, err := c2.HelloWith(t.Context(), "cortex", "Cortex")
	if err != nil {
		t.Fatalf("c2 HelloWith: %v", err)
	}
	if len(h2.Clients) != 2 {
		t.Fatalf("expected 2 clients in h2, got %+v", h2.Clients)
	}

	// c1 should receive clients_changed with both clients.
	cc := waitNote(t, c1.Notifications(), func(n Notification) bool { return n.Type == "clients_changed" })
	if len(cc.Clients) != 2 {
		t.Fatalf("expected 2 clients in clients_changed, got %+v", cc.Clients)
	}

	// c1 sends a prompt; c2 must observe operation_started (nil RequestID), delta, and operation_finished.
	opID, err := c1.Prompt(t.Context(), "hi from tui", nil)
	if err != nil {
		t.Fatalf("c1 Prompt: %v", err)
	}

	started := waitNote(t, c2.Notifications(), func(n Notification) bool { return n.Type == "operation_started" })
	if started.OperationID != opID {
		t.Fatalf("c2 saw op %q, want %q", started.OperationID, opID)
	}
	if started.OpStarted.RequestID != nil {
		t.Fatalf("c2 should not receive c1's request_id, got %v", *started.OpStarted.RequestID)
	}

	delta := waitNote(t, c2.Notifications(), func(n Notification) bool {
		return n.Type == "event" && n.Event != nil && n.Event.Kind == core.EvDelta
	})
	if delta.Event.Delta.Text != "hello back" {
		t.Fatalf("unexpected delta: %+v", delta.Event)
	}

	fin := waitNote(t, c2.Notifications(), func(n Notification) bool { return n.Type == "operation_finished" })
	if fin.OpFinished.Outcome != "completed" {
		t.Fatalf("unexpected outcome: %+v", fin.OpFinished)
	}

	// State change from c1 broadcasts state_changed to c2.
	if err := c1.SetReadOnly(t.Context(), true); err != nil {
		t.Fatalf("SetReadOnly: %v", err)
	}
	sc := waitNote(t, c2.Notifications(), func(n Notification) bool { return n.Type == "state_changed" })
	if sc.StateChanged == nil || !sc.StateChanged.ReadOnly {
		t.Fatalf("expected ReadOnly=true in state_changed, got %+v", sc.StateChanged)
	}

	if err := c2.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("hub did not exit after shutdown")
	}
}

func TestHubLateJoinAndTakeover(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	sock, done, _ := startTestHub(t, 2*time.Second, func(ctx context.Context, sink core.Sink, q core.QueuedMessage) error {
		sink.Emit(core.Event{Kind: core.EvDelivered, Queued: &q})
		sink.Emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "part1 "}})
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		sink.Emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "part2"}})
		return nil
	})

	tuiClient, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatalf("DialUnix tui: %v", err)
	}
	defer func() { _ = tuiClient.Close() }()
	if _, err := tuiClient.HelloWith(t.Context(), "tui", "Terminal"); err != nil {
		t.Fatalf("tui hello: %v", err)
	}
	if _, err := tuiClient.Prompt(t.Context(), "long run", nil); err != nil {
		t.Fatalf("tui prompt: %v", err)
	}
	<-started

	// Cortex joins mid-turn and must see live.text == "part1 " in hello state.
	cortexClient, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatalf("DialUnix cortex: %v", err)
	}
	defer func() { _ = cortexClient.Close() }()
	hc, err := cortexClient.HelloWith(t.Context(), "cortex", "Cortex")
	if err != nil {
		t.Fatalf("cortex hello: %v", err)
	}
	if !hc.State.Running || hc.State.Live == nil || hc.State.Live.Text != "part1 " {
		t.Fatalf("expected live mid-turn snapshot 'part1 ', got running=%v live=%+v", hc.State.Running, hc.State.Live)
	}

	// Cortex takes over by detaching kind="tui".
	detached, err := cortexClient.DetachClient(t.Context(), "", "tui")
	if err != nil {
		t.Fatalf("DetachClient: %v", err)
	}
	if len(detached) != 1 {
		t.Fatalf("expected 1 detached client, got %v", detached)
	}
	note := waitNote(t, tuiClient.Notifications(), func(n Notification) bool { return n.Type == "detached" })
	if note.Detached == nil || note.Detached.Reason != "takeover" {
		t.Fatalf("expected takeover detached note, got %+v", note.Detached)
	}

	// Turn should still finish cleanly and deliver part2 to Cortex.
	close(release)
	delta2 := waitNote(t, cortexClient.Notifications(), func(n Notification) bool {
		return n.Type == "event" && n.Event != nil && n.Event.Kind == core.EvDelta && n.Event.Delta.Text == "part2"
	})
	_ = delta2
	waitNote(t, cortexClient.Notifications(), func(n Notification) bool { return n.Type == "operation_finished" })

	_ = cortexClient.Shutdown(t.Context())
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHubDisconnectMidTurnAndGracePeriod(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	finishedRun := make(chan struct{})
	sock, done, _ := startTestHub(t, 120*time.Millisecond, func(ctx context.Context, sink core.Sink, q core.QueuedMessage) error {
		sink.Emit(core.Event{Kind: core.EvDelivered, Queued: &q})
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		close(finishedRun)
		return nil
	})

	c1, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatalf("DialUnix: %v", err)
	}
	if _, err := c1.HelloWith(t.Context(), "tui", "Terminal"); err != nil {
		t.Fatalf("hello: %v", err)
	}
	if _, err := c1.Prompt(t.Context(), "keep running after disconnect", nil); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	<-started

	// Disconnect the only client mid-turn: the turn must NOT be cancelled.
	_ = c1.Detach(t.Context())
	_ = c1.Close()

	// Wait longer than the 120ms grace period while the turn is still running.
	time.Sleep(200 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("hub exited while turn was still running: %v", err)
	default:
	}

	// Let the turn finish -> now idle with 0 clients -> grace period should exit the hub.
	close(release)
	<-finishedRun

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("hub exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hub did not exit after idle grace period")
	}
}

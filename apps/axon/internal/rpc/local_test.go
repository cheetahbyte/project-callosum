package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

func TestOpenLocalRunsPromptThroughHub(t *testing.T) {
	rt := newDriverRuntime(t)
	open := func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		sink := o.Sink
		rt.run = func(_ context.Context, q core.QueuedMessage) error {
			sink.Emit(core.Event{Kind: core.EvDelivered, Queued: &q})
			sink.Emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "local reply"}})
			return nil
		}
		return rt, nil
	}
	c, err := openLocal(t.Context(), HubOptions{open: open})
	if err != nil {
		t.Fatalf("openLocal: %v", err)
	}
	defer func() { _ = c.Close() }()

	h, err := c.HelloWith(t.Context(), "tui", "Terminal")
	if err != nil {
		t.Fatalf("HelloWith: %v", err)
	}
	if h.State.SessionID != rt.Log.ID() || len(h.Clients) != 1 || h.Clients[0].Kind != "tui" {
		t.Fatalf("hello: session %q clients %+v, want session %q and one tui client", h.State.SessionID, h.Clients, rt.Log.ID())
	}
	opID, err := c.Prompt(t.Context(), "hi", nil)
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	delta := waitNote(t, c.Notifications(), func(n Notification) bool {
		return n.Type == "event" && n.Event != nil && n.Event.Kind == core.EvDelta
	})
	if delta.OperationID != opID || delta.Event.Delta.Text != "local reply" {
		t.Fatalf("delta: op %q text %q, want op %q text %q", delta.OperationID, delta.Event.Delta.Text, opID, "local reply")
	}
	fin := waitNote(t, c.Notifications(), func(n Notification) bool { return n.Type == "operation_finished" })
	if fin.OpFinished.Outcome != "completed" {
		t.Fatalf("outcome %q, want completed", fin.OpFinished.Outcome)
	}
}

func TestOpenLocalCloseCancelsWorkAndClosesSession(t *testing.T) {
	rt := newDriverRuntime(t)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	closed := make(chan string, 1)
	rt.close = func(_ context.Context, reason string) { closed <- reason }
	rt.run = func(ctx context.Context, _ core.QueuedMessage) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}
	c, err := openLocal(t.Context(), HubOptions{open: func(context.Context, app.Options) (*sessionRuntime, error) { return rt, nil }})
	if err != nil {
		t.Fatalf("openLocal: %v", err)
	}
	if _, err := c.Hello(t.Context()); err != nil {
		t.Fatalf("Hello: %v", err)
	}
	if _, err := c.Prompt(t.Context(), "block", nil); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not start")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- c.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	// Close returns only after cleanup, so both already happened.
	select {
	case <-cancelled:
	default:
		t.Fatal("Close returned before the running operation was cancelled")
	}
	select {
	case reason := <-closed:
		if reason != "other" {
			t.Fatalf("session closed with reason %q, want other", reason)
		}
	default:
		t.Fatal("Close returned before the session was closed")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestOpenLocalReturnsStartupError(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir()) // no Soma connection configured
	c, err := OpenLocal(t.Context(), app.Options{Cwd: t.TempDir()})
	if err == nil || c != nil {
		t.Fatalf("OpenLocal = %v, %v; want nil client and a startup error", c, err)
	}
}

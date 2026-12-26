//go:build darwin || linux

package hosted_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func enqueueAfter(ctx context.Context, t *testing.T, rt *runtime.Runtime, run wire.Snapshot, message string) runtime.QueuedMessage {
	t.Helper()
	m, err := rt.EnqueueMessage(ctx, runtime.EnqueueRequest{ConversationID: run.ConversationID, AfterRunID: run.RunID, Message: message, RequestID: "req-" + message})
	if err != nil || m.State != runtime.QueueQueued {
		t.Fatalf("enqueue %s = %+v, %v; want it queued", message, m, err)
	}
	return m
}

// awaitQueue waits until the messages of conversation are in the states of
// want, such as "first=started second=held:cancelled".
func awaitQueue(ctx context.Context, t *testing.T, rt *runtime.Runtime, conversation, want string) runtime.QueueView {
	t.Helper()
	for {
		view, err := rt.ReadQueue(ctx, conversation)
		if err != nil {
			t.Fatalf("read queue, want %q: %v", want, err)
		}
		states := make([]string, len(view.Messages))
		for i, m := range view.Messages {
			states[i] = m.Message + "=" + m.State
			if m.HoldReason != "" {
				states[i] += ":" + m.HoldReason
			}
		}
		got := strings.Join(states, " ")
		if got == want {
			return view
		}
		select {
		case <-ctx.Done():
			t.Fatalf("queue = %q, want %q", got, want)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// wantIdle gives the host several queue polls to start something it must not.
func (e *durableEnv) wantIdle(ctx context.Context, c *client.Client, requests int) {
	e.t.Helper()
	time.Sleep(800 * time.Millisecond)
	e.wantModelRequests(requests)
	if ids := listed(ctx, e.t, c); len(ids) != 0 {
		e.t.Errorf("listed = %v, want no active run", ids)
	}
}

func wantTurns(ctx context.Context, t *testing.T, rt *runtime.Runtime, conversation string, prompts, runs []string) {
	t.Helper()
	turns, err := rt.Turns(ctx, conversation)
	if err != nil {
		t.Fatal(err)
	}
	var gotPrompts, gotRuns []string
	for _, turn := range turns {
		gotPrompts, gotRuns = append(gotPrompts, turn.Prompt), append(gotRuns, turn.RunID)
	}
	if !slices.Equal(gotPrompts, prompts) || !slices.Equal(gotRuns, runs) {
		t.Errorf("turns = %q in runs %q, want %q in runs %q", gotPrompts, gotRuns, prompts, runs)
	}
}

func TestQueueRunsInOrderOnTheHostWithoutAClient(t *testing.T) {
	ctx := testCtx(t)
	answers := []string{"A done.", "First done.", "Second done."}
	gates := []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	e := newDurableEnv(t, func(n int, s *somaSession) {
		if n >= len(gates) {
			t.Errorf("unexpected model request %d", n)
			return
		}
		s.start()
		if s.wait(gates[n]) {
			s.answer(answers[n])
		}
	})
	e.serve(e.runtime(runtime.Seams{}))
	starter := client.New(e.path)
	a := start(ctx, t, starter, "req-a", "work")
	receive(ctx, t, e.f.dispatched)
	desktop := e.runtime(runtime.Seams{})
	enqueueAfter(ctx, t, desktop, a, "first")
	enqueueAfter(ctx, t, desktop, a, "second")
	starter.CloseIdleConnections()
	release(ctx, t, gates[0])

	receive(ctx, t, e.f.dispatched)
	view := awaitQueue(ctx, t, desktop, a.ConversationID, "first=started second=queued")
	first := view.Messages[0].RunID
	late := client.New(e.path)
	runs, err := late.List(ctx)
	if err != nil || len(runs) != 1 || runs[0].RunID != first || runs[0].ConversationID != a.ConversationID || view.LiveRunID != first {
		t.Fatalf("listed = %s, %v; want the live run %s of %s", dump(runs), err, first, a.ConversationID)
	}
	o := follow(ctx, t, late, first, client.Latest()).connected(ctx)
	release(ctx, t, gates[1])
	frames, err := o.end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, client.View{}, frames), first, answers[1], "completed")
	late.CloseIdleConnections()

	receive(ctx, t, e.f.dispatched)
	second := awaitQueue(ctx, t, desktop, a.ConversationID, "first=started second=started").Messages[1].RunID
	release(ctx, t, gates[2])
	endHostedTurn(ctx, t, client.New(e.path), second, answers[2])
	e.wantIdle(ctx, client.New(e.path), 3)
	wantTurns(ctx, t, desktop, a.ConversationID, []string{"work", "first", "second"}, []string{a.RunID, first, second})
}

func TestQueueHeldByACancelRefusesAManualStartUntilReleased(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.awaitAbort()
			return
		}
		s.answer("First done.")
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	a := start(ctx, t, c, "req-a", "work")
	receive(ctx, t, e.f.dispatched)
	desktop := e.runtime(runtime.Seams{})
	q := enqueueAfter(ctx, t, desktop, a, "first")
	if _, err := c.Cancel(ctx, a.RunID); err != nil {
		t.Fatal(err)
	}
	if view := awaitQueue(ctx, t, desktop, a.ConversationID, "first=held:cancelled"); view.SendNowID != q.ID {
		t.Errorf("held queue = %+v, want %s to be releasable", view, q.ID)
	}
	if _, err := follow(ctx, t, c, a.RunID, client.Latest()).end(ctx); err != nil {
		t.Fatal(err)
	}

	_, err := c.Start(ctx, wire.StartRequest{RequestID: "req-manual", Prompt: "manual", ConversationID: a.ConversationID})
	wantCode(t, "a manual start while the queue is held", err, wire.CodeConversationBusy)
	e.wantIdle(ctx, c, 1)
	wantTurns(ctx, t, desktop, a.ConversationID, []string{"work"}, []string{a.RunID})

	if _, err = desktop.ReleaseQueue(ctx, a.ConversationID, q.ID); err != nil {
		t.Fatal(err)
	}
	run := awaitQueue(ctx, t, desktop, a.ConversationID, "first=started").Messages[0].RunID
	endHostedTurn(ctx, t, c, run, "First done.")
	e.wantIdle(ctx, c, 2)
	wantTurns(ctx, t, desktop, a.ConversationID, []string{"work", "first"}, []string{a.RunID, run})
}

func TestQueueIsHeldAfterAHostRestartUntilReleased(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.awaitAbort()
			return
		}
		s.answer("First done.")
	})
	h := e.serve(e.runtime(runtime.Seams{}))
	a := start(ctx, t, client.New(e.path), "req-a", "work")
	receive(ctx, t, e.f.dispatched)
	desktop := e.runtime(runtime.Seams{})
	q := enqueueAfter(ctx, t, desktop, a, "first")
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}

	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	e.wantIdle(ctx, c, 1)
	if view := awaitQueue(ctx, t, desktop, a.ConversationID, "first=held:cancelled"); view.SendNowID != q.ID {
		t.Errorf("held queue = %+v, want %s to be releasable", view, q.ID)
	}
	if _, err := desktop.ReleaseQueue(ctx, a.ConversationID, q.ID); err != nil {
		t.Fatal(err)
	}
	run := awaitQueue(ctx, t, desktop, a.ConversationID, "first=started").Messages[0].RunID
	endHostedTurn(ctx, t, c, run, "First done.")
	e.wantIdle(ctx, c, 2)
	wantTurns(ctx, t, desktop, a.ConversationID, []string{"work", "first"}, []string{a.RunID, run})
}

func TestQueueOfAPlacedConversationRunsOnItsOriginHost(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		if s.wait(gate) {
			s.answer("Done.")
		}
	})
	codingRepo(t, e.workspace)
	rt := e.runtime(runtime.Seams{})
	if _, err := rt.CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	e.serve(rt)
	c := client.New(e.path)
	started, err := c.Start(ctx, wire.StartRequest{RequestID: "req-a", Prompt: "work", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	a := started.Run
	if a.Workspace == "" || a.Workspace == e.workspace {
		t.Fatalf("start = %s, want a checkout of its own", dump(a))
	}
	receive(ctx, t, e.f.dispatched)
	placed := *e
	placed.workspace = a.Workspace
	desktop := placed.runtime(runtime.Seams{})
	enqueueAfter(ctx, t, desktop, a, "first")
	release(ctx, t, gate)

	receive(ctx, t, e.f.dispatched)
	run := awaitQueue(ctx, t, desktop, a.ConversationID, "first=started").Messages[0].RunID
	live, err := c.Snapshot(ctx, run)
	if err != nil || live.Status != wire.StatusActive || live.NotOwned || live.Workspace != a.Workspace || live.OwnerWorkspace != e.workspace || live.ConversationID != a.ConversationID {
		t.Errorf("queued run = %s, %v; want it active in %s of %s", dump(live), err, a.Workspace, a.ConversationID)
	}
	release(ctx, t, gate)
	endHostedTurn(ctx, t, c, run, "Done.")
	e.wantIdle(ctx, c, 2)
	wantTurns(ctx, t, desktop, a.ConversationID, []string{"work", "first"}, []string{a.RunID, run})
}

func TestQueueRequestPrefixIsReservedOnTheHost(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Done.")
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	_, err := c.Start(ctx, wire.StartRequest{RequestID: runtime.QueuedRequestPrefix + "1", Prompt: "work"})
	wantCode(t, "a start with the reserved prefix", err, wire.CodeInvalidRequest)
	e.wantModelRequests(0)

	run := start(ctx, t, c, "other/1", "work")
	endHostedTurn(ctx, t, c, run.RunID, "Done.")
	e.wantModelRequests(1)
}

package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// queueHost is a host whose dispatched runs reach gateway by environment, as
// a queued message names no model.
func queueHost(t *testing.T, gateway *scripted, seams runtime.Seams) (rt *runtime.Runtime, opt runtime.Options) {
	t.Helper()
	_, workspace, dataDir := host(t, runtime.Seams{})
	env := map[string]string{"SOMA_URL": gateway.srv.URL, "SOMA_TOKEN": "fixture-token", "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "test-model"}
	opt = runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: seams, Environment: func(k string) string { return env[k] }}
	return runtime.New(opt), opt
}

func serveQueue(t *testing.T, rt *runtime.Runtime) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = rt.ServeQueue(ctx, nil)
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func enqueue(t *testing.T, rt *runtime.Runtime, after runtime.Accepted, id, message string) runtime.QueuedMessage {
	t.Helper()
	m, err := rt.EnqueueMessage(t.Context(), runtime.EnqueueRequest{ConversationID: after.ConversationID, AfterRunID: after.RunID, Message: message, RequestID: id})
	if err != nil {
		t.Fatalf("enqueue %s: %v", id, err)
	}
	return m
}

func readQueue(t *testing.T, rt *runtime.Runtime, conversation string) runtime.QueueView {
	t.Helper()
	view, err := rt.ReadQueue(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func queueStates(view runtime.QueueView) string {
	var out []string
	for _, m := range view.Messages {
		s := m.Message + "=" + m.State
		if m.HoldReason != "" {
			s += ":" + m.HoldReason
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func awaitQueue(t *testing.T, rt *runtime.Runtime, conversation, want string) runtime.QueueView {
	t.Helper()
	ctx := deadline(t)
	for {
		view := readQueue(t, rt, conversation)
		if queueStates(view) == want && view.LiveRunID == "" {
			return view
		}
		select {
		case <-ctx.Done():
			t.Fatalf("queue = %q (live %q), want %q", queueStates(view), view.LiveRunID, want)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func queueRefused(t *testing.T, rt *runtime.Runtime, conversation string) {
	t.Helper()
	_, err := rt.Run(deadline(t), runtime.Request{Prompt: "manual", Conversation: conversation, NextTurn: true}, nil)
	_ = lifeRefusal(t, err, runtime.RefusedQueuePending)
}

// cancelledWithQueue leaves a cancelled run with messages queued behind it.
func cancelledWithQueue(t *testing.T, rt *runtime.Runtime, g *lifeGate, messages ...string) (runtime.Accepted, []runtime.QueuedMessage) {
	t.Helper()
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	var seen events
	done := make(chan inference.Result, 1)
	go func() {
		res, _ := rt.Run(ctx, runtime.Request{Prompt: lifeHold}, seen.observe)
		done <- res
	}()
	t.Cleanup(g.openGate)
	<-g.entered
	run := seen.accepted(t)
	var queued []runtime.QueuedMessage
	for _, m := range messages {
		queued = append(queued, enqueue(t, rt, run, "req-"+m, m))
	}
	cancel()
	if res := <-done; res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("outcome = %s", res.Outcome)
	}
	return run, queued
}

func TestQueuedMessagesStartInOrderWithoutAClient(t *testing.T) {
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	rt, opt := queueHost(t, gateway, runtime.Seams{})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold}, g)
	a := run.seen.accepted(t)
	client := runtime.New(opt)
	if _, err := client.Steer(t.Context(), a.RunID, "steered", "steer-1"); err != nil {
		t.Fatal(err)
	}
	q1 := enqueue(t, client, a, "r1", "first")
	enqueue(t, client, a, "r2", "second")
	if again := enqueue(t, client, a, "r1", "first"); again.ID != q1.ID {
		t.Errorf("resend = %+v, want %s", again, q1.ID)
	}
	if got := readQueue(t, client, a.ConversationID); queueStates(got) != "first=queued second=queued" || got.LiveRunID != a.RunID || got.SendNowID != "" {
		t.Errorf("live queue = %+v", got)
	}
	serveQueue(t, runtime.New(opt))
	if res, err := run.finish(t, g); err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run = %+v, %v", res, err)
	}
	view := awaitQueue(t, client, a.ConversationID, "first=started second=started")
	turns, err := client.Turns(t.Context(), a.ConversationID)
	if err != nil || len(turns) != 3 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	if turns[0].Steering[0].State != "delivered" || turns[1].Prompt != "first" || turns[2].Prompt != "second" ||
		turns[1].RunID != view.Messages[0].RunID || turns[2].RunID != view.Messages[1].RunID {
		t.Errorf("turns = %+v, queue = %+v", turns, view)
	}
	if again := enqueue(t, client, a, "r1", "first"); again.State != runtime.QueueStarted || again.RunID != turns[1].RunID {
		t.Errorf("resend after the start = %+v", again)
	}
	if got := len(gateway.requests()); got != 4 {
		t.Errorf("model requests = %d, want 4", got)
	}
}

func TestCancelledRunHoldsTheQueueUntilItIsReleased(t *testing.T) {
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	rt, opt := queueHost(t, gateway, runtime.Seams{})
	run, queued := cancelledWithQueue(t, rt, g, "first", "second", "third")
	serveQueue(t, runtime.New(opt))
	time.Sleep(600 * time.Millisecond)
	view := awaitQueue(t, rt, run.ConversationID, "first=held:cancelled second=held:cancelled third=held:cancelled")
	if view.SendNowID != queued[0].ID || len(gateway.requests()) != 1 {
		t.Fatalf("held queue = %+v after %d requests", view, len(gateway.requests()))
	}
	queueRefused(t, rt, run.ConversationID)
	if _, err := rt.ReleaseQueue(t.Context(), run.ConversationID, queued[1].ID); !errors.Is(err, runtime.ErrQueueNotHeld) {
		t.Errorf("release of the second = %v", err)
	}
	if _, err := rt.DiscardQueuedMessage(t.Context(), run.ConversationID, queued[0].ID); err != nil {
		t.Fatal(err)
	}
	view = awaitQueue(t, rt, run.ConversationID, "first=discarded second=held:cancelled third=held:cancelled")
	if _, err := rt.ReleaseQueue(t.Context(), run.ConversationID, view.SendNowID); err != nil {
		t.Fatal(err)
	}
	awaitQueue(t, rt, run.ConversationID, "first=discarded second=started third=started")
	if turns, err := rt.Turns(t.Context(), run.ConversationID); err != nil || len(turns) != 3 {
		t.Errorf("turns = %d, %v; want each message once", len(turns), err)
	}
}

func TestDeadRunHoldsTheQueueAcrossARestart(t *testing.T) {
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("l1", "list", `{"path":"."}`))
		}
		return answer("answer")
	})
	var crashed, observer *runtime.Runtime
	var a runtime.Accepted
	crashed, opt := queueHost(t, gateway, runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			enqueue(t, observer, a, "r1", "first")
			panic(lifeCrash{})
		}
	}})
	opt.Seams = runtime.Seams{}
	observer = runtime.New(opt)
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v", r)
			}
		}()
		_, err := crashed.Run(deadline(t), runtime.Request{Prompt: "dies"}, func(ev runtime.Event) {
			if ev.Kind == runtime.EventAccepted {
				a = *ev.Accepted
			}
		})
		t.Fatalf("run returned %v instead of crashing", err)
	}()
	restarted := runtime.New(opt)
	if got := queueStates(readQueue(t, restarted, a.ConversationID)); got != "first=held:interrupted" {
		t.Errorf("before recovery = %q", got)
	}
	if err := restarted.Recover(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	serveQueue(t, restarted)
	time.Sleep(600 * time.Millisecond)
	view := awaitQueue(t, restarted, a.ConversationID, "first=held:interrupted")
	if len(gateway.requests()) != 1 {
		t.Fatal("a held message was sent")
	}
	if _, err := restarted.ReleaseQueue(t.Context(), a.ConversationID, view.SendNowID); err != nil {
		t.Fatal(err)
	}
	awaitQueue(t, restarted, a.ConversationID, "first=started")
	if len(gateway.requests()) != 2 {
		t.Errorf("requests = %d, want 2", len(gateway.requests()))
	}
}

func TestQueuedMessageStartsAfterARestartWhenItsRunCompleted(t *testing.T) {
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	rt, opt := queueHost(t, gateway, runtime.Seams{})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold}, g)
	a := run.seen.accepted(t)
	enqueue(t, rt, a, "r1", "first")
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
	queueRefused(t, rt, a.ConversationID)
	enqueue(t, rt, a, "r2", "late")
	first, second := runtime.New(opt), runtime.New(opt)
	serveQueue(t, first)
	serveQueue(t, second)
	awaitQueue(t, rt, a.ConversationID, "first=started late=started")
	if turns, err := rt.Turns(t.Context(), a.ConversationID); err != nil || len(turns) != 3 {
		t.Errorf("turns = %d, %v; two dispatchers must start each message once", len(turns), err)
	}
}

func TestEditAndDiscardChangeOnlyWaitingMessages(t *testing.T) {
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	rt, _ := queueHost(t, gateway, runtime.Seams{})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold}, g)
	a := run.seen.accepted(t)
	q1, q2 := enqueue(t, rt, a, "r1", "first"), enqueue(t, rt, a, "r2", "second")
	if m, err := rt.EditQueuedMessage(t.Context(), a.ConversationID, q1.ID, "edited"); err != nil || m.Message != "edited" {
		t.Fatalf("edit = %+v, %v", m, err)
	}
	if again := enqueue(t, rt, a, "r1", "first"); again.ID != q1.ID || again.Message != "edited" {
		t.Errorf("resend after an edit = %+v", again)
	}
	for range 2 {
		if m, err := rt.DiscardQueuedMessage(t.Context(), a.ConversationID, q2.ID); err != nil || m.State != runtime.QueueDiscarded {
			t.Fatalf("discard = %+v, %v", m, err)
		}
	}
	if _, err := rt.EditQueuedMessage(t.Context(), a.ConversationID, q2.ID, "again"); !errors.Is(err, runtime.ErrQueuedMessageDiscarded) {
		t.Errorf("edit of a discarded message = %v", err)
	}
	serveQueue(t, rt)
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
	view := awaitQueue(t, rt, a.ConversationID, "edited=started second=discarded")
	for name, change := range map[string]func() (runtime.QueuedMessage, error){
		"edit": func() (runtime.QueuedMessage, error) {
			return rt.EditQueuedMessage(t.Context(), a.ConversationID, q1.ID, "x")
		},
		"discard": func() (runtime.QueuedMessage, error) {
			return rt.DiscardQueuedMessage(t.Context(), a.ConversationID, q1.ID)
		},
	} {
		if m, err := change(); !errors.Is(err, runtime.ErrQueuedMessageStarted) || m.RunID == "" || m.RunID != view.Messages[0].RunID {
			t.Errorf("%s of a started message = %+v, %v", name, m, err)
		}
	}
	lifeComplete(t, rt, runtime.Request{Prompt: "manual", Conversation: a.ConversationID, NextTurn: true})
}

func TestEnqueueRefusalsRecordNothing(t *testing.T) {
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	rt, _ := queueHost(t, gateway, runtime.Seams{})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold}, g)
	a := run.seen.accepted(t)
	_, side := lifeComplete(t, rt, runtime.Request{Prompt: "side", Conversation: a.ConversationID, FollowUpDuring: a.RunID})
	put := func(conversation, after, id, message string) error {
		_, err := rt.EnqueueMessage(t.Context(), runtime.EnqueueRequest{ConversationID: conversation, AfterRunID: after, Message: message, RequestID: id})
		return err
	}
	lifeInputError(t, put(a.ConversationID, a.RunID, "e1", " \n"), "message")
	lifeInputError(t, put(a.ConversationID, a.RunID, "e2", strings.Repeat("x", runtime.MaxQueuedMessageBytes+1)), "message")
	lifeInputError(t, put(side.ConversationID, side.RunID, "e3", "in the side chat"), "conversation")
	if err := put(a.ConversationID, side.RunID, "e4", "after another chat"); !errors.Is(err, runtime.ErrRunNotFound) {
		t.Errorf("run of another conversation = %v", err)
	}
	if _, err := rt.Steer(t.Context(), a.RunID, "steered", "used"); err != nil {
		t.Fatal(err)
	}
	if err := put(a.ConversationID, a.RunID, "used", "reuses steering"); !errors.Is(err, runtime.ErrRequestReused) {
		t.Errorf("request of steering = %v", err)
	}
	if got := readQueue(t, rt, a.ConversationID); len(got.Messages) != 0 {
		t.Fatalf("refusals queued %+v", got.Messages)
	}
	enqueue(t, rt, a, "r1", "first")
	if err := put(a.ConversationID, a.RunID, "r1", "other"); !errors.Is(err, runtime.ErrRequestReused) {
		t.Errorf("request ID with other text = %v", err)
	}
	if _, err := rt.Steer(t.Context(), a.RunID, "first", "r1"); !errors.Is(err, runtime.ErrRequestReused) {
		t.Errorf("steering with a queued request = %v", err)
	}
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "first", RequestID: "r1"}, nil); !errors.Is(err, runtime.ErrRequestReused) {
		t.Errorf("start with a queued request = %v", err)
	}
}

func TestQueuedMessageWaitsForTheWorkspaceWriter(t *testing.T) {
	first, other := lifeNewGate(), lifeNewGate()
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if lastText(req) == "other work" {
			other.hold()
			return answer("other done")
		}
		return lifeStep(first)(n, req)
	})
	rt, _ := queueHost(t, gateway, runtime.Seams{})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold}, first)
	a := run.seen.accepted(t)
	enqueue(t, rt, a, "r1", "first")
	if _, err := run.finish(t, first); err != nil {
		t.Fatal(err)
	}
	busy := lifeStart(t, rt, runtime.Request{Prompt: "other work"}, other)
	serveQueue(t, rt)
	time.Sleep(600 * time.Millisecond)
	if got := queueStates(readQueue(t, rt, a.ConversationID)); got != "first=queued" {
		t.Errorf("queue while another chat writes = %q", got)
	}
	if _, err := busy.finish(t, other); err != nil {
		t.Fatal(err)
	}
	awaitQueue(t, rt, a.ConversationID, "first=started")
}

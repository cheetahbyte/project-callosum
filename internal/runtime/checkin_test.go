package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestCheckInWaitsThenUsesFreshScopedMemoryAndSavesOneOutcome(t *testing.T) {
	clock := &vclock{now: commandAt.Add(-time.Second)}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	other := reopen(dataDir, workspace)
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	sibling := assign(t, rt, a.ID, "unrelated responsibility")
	remember(t, rt, a.ID, sibling.ID, "unrelated memory")
	stale := remember(t, rt, a.ID, r.ID, "stale memory")
	gateway := done(t)
	var waiting bool
	opt := runtime.CheckInOptions{
		TriggerOptions: runtime.TriggerOptions{TriggerID: "check-build", Model: gateway.model()},
		At:             commandAt, StartWithin: time.Second, Timeout: time.Minute,
		Waiting: func(w runtime.CheckInWindow) {
			if waiting || !w.At.Equal(commandAt) || !w.Deadline.Equal(commandAt.Add(time.Second)) {
				t.Fatalf("waiting = %+v, repeated = %v", w, waiting)
			}
			waiting = true
		},
	}
	clock.onSleep = func(now time.Time, _ time.Duration) {
		if !waiting || !now.Before(commandAt) || len(gateway.requests()) != 0 {
			t.Fatal("expected waiting progress and zero model requests before due")
		}
		assertNoCheckInWork(t, other, a.ID)
		remember(t, other, a.ID, "", "fresh assistant memory")
		remember(t, other, a.ID, r.ID, "fresh scoped memory")
		if _, err := other.Forget(t.Context(), stale.ID); err != nil {
			t.Fatal(err)
		}
	}
	w, result, err := rt.ScheduleCheckIn(t.Context(), r.ID, opt)
	if err != nil || result.Outcome != inference.OutcomeCompleted || !waiting {
		t.Fatalf("check-in = %+v, %v; waiting = %v", result, err, waiting)
	}
	reqs := gateway.requests()
	if len(reqs) != 1 {
		t.Fatalf("model got %d requests, want one", len(reqs))
	}
	prompt := promptOf(reqs[0])
	for _, want := range []string{"review the build", "fresh assistant memory", "fresh scoped memory"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt %q missing %q", prompt, want)
		}
	}
	for _, leak := range []string{"unrelated memory", "stale memory"} {
		if strings.Contains(prompt, leak) {
			t.Errorf("prompt includes %q", leak)
		}
	}

	fresh := reopen(dataDir, workspace)
	var saved []runtime.AssistantWork
	for _, v := range inspectAssistant(t, fresh, a.ID).Responsibilities {
		saved = append(saved, v.Work...)
	}
	if len(saved) != 1 || saved[0].ID != "check-build" || saved[0].AssistantID != a.ID || saved[0].ResponsibilityID != r.ID ||
		saved[0].RunID == "" || saved[0].RunID != w.RunID || saved[0].ConversationID == "" || saved[0].ConversationID != w.ConversationID || saved[0].Outcome != "completed" {
		t.Fatalf("reopened work = %+v, returned %+v", saved, w)
	}
	rec, err := fresh.RunRecord(t.Context(), w.RunID)
	if err != nil || rec.ClientRequest != "assistant-trigger:check-build" || rec.ConversationID != w.ConversationID || rec.Outcome != "completed" {
		t.Fatalf("run record = %+v, %v", rec, err)
	}
}

func TestCheckInCancelledWhileWaitingReturnsWithoutAnotherSleep(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clock := &vclock{now: commandAt.Add(-time.Second)}
	rt, _, _ := host(t, runtime.Seams{Now: clock.Now, Sleep: func(context.Context, time.Duration) {
		if ctx.Err() != nil {
			t.Fatal("check-in tried to sleep again after cancellation")
		}
		cancel()
	}})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	gateway := done(t)
	opt := runtime.CheckInOptions{
		TriggerOptions: runtime.TriggerOptions{TriggerID: "cancelled", Model: gateway.model()},
		At:             commandAt, StartWithin: time.Second, Timeout: time.Minute,
	}
	w, _, err := rt.ScheduleCheckIn(ctx, r.ID, opt)
	if !errors.Is(err, context.Canceled) || w.ID != "" || len(gateway.requests()) != 0 {
		t.Fatalf("cancelled check-in = %+v, %v; requests = %d", w, err, len(gateway.requests()))
	}
	assertNoCheckInWork(t, rt, a.ID)
}

func TestCheckInWakeAtExclusiveDeadlineDoesNotTrigger(t *testing.T) {
	clock := &vclock{now: commandAt.Add(-time.Second)}
	rt, _, _ := host(t, runtime.Seams{Now: clock.Now, Sleep: func(context.Context, time.Duration) {
		clock.set(commandAt.Add(time.Second))
	}})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	gateway := done(t)
	opt := runtime.CheckInOptions{
		TriggerOptions: runtime.TriggerOptions{TriggerID: "late", Model: gateway.model()},
		At:             commandAt, StartWithin: time.Second, Timeout: time.Minute,
	}
	w, _, err := rt.ScheduleCheckIn(t.Context(), r.ID, opt)
	if !errors.Is(err, runtime.ErrCheckInMissed) || w.ID != "" || len(gateway.requests()) != 0 {
		t.Fatalf("late check-in = %+v, %v; requests = %d", w, err, len(gateway.requests()))
	}
	assertNoCheckInWork(t, rt, a.ID)
}

func TestCheckInValidatesStableIDAndBoundsBeforeWaiting(t *testing.T) {
	clock := &vclock{now: commandAt.Add(-time.Second)}
	rt, _, _ := host(t, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	gateway := done(t)
	for _, tc := range []struct {
		name string
		edit func(*runtime.CheckInOptions)
	}{
		{"missing ID", func(o *runtime.CheckInOptions) { o.TriggerID = "" }},
		{"invalid ID", func(o *runtime.CheckInOptions) { o.TriggerID = "bad\nid" }},
		{"oversized ID", func(o *runtime.CheckInOptions) { o.TriggerID = strings.Repeat("x", runtime.MaxTriggerID+1) }},
		{"missing due time", func(o *runtime.CheckInOptions) { o.At = time.Time{} }},
		{"no start window", func(o *runtime.CheckInOptions) { o.StartWithin = 0 }},
		{"no run timeout", func(o *runtime.CheckInOptions) { o.Timeout = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := runtime.CheckInOptions{
				TriggerOptions: runtime.TriggerOptions{TriggerID: "valid", Model: gateway.model()},
				At:             commandAt, StartWithin: time.Second, Timeout: time.Minute,
				Waiting: func(runtime.CheckInWindow) { t.Error("waited on invalid input") },
			}
			tc.edit(&opt)
			w, _, err := rt.ScheduleCheckIn(t.Context(), r.ID, opt)
			if _, ok := errors.AsType[*inference.InputError](err); !ok || w.ID != "" {
				t.Fatalf("invalid check-in = %+v, %v; want an input error", w, err)
			}
		})
	}
	if len(gateway.requests()) != 0 {
		t.Error("invalid submissions contacted the model")
	}
	assertNoCheckInWork(t, rt, a.ID)
}

func TestCheckInRefusesResponsibilityEndedWhileWaiting(t *testing.T) {
	clock := &vclock{now: commandAt.Add(-time.Second)}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	gateway := done(t)
	clock.onSleep = func(time.Time, time.Duration) {
		if _, err := reopen(dataDir, workspace).EndResponsibility(t.Context(), r.ID); err != nil {
			t.Fatal(err)
		}
	}
	w, _, err := rt.ScheduleCheckIn(t.Context(), r.ID, runtime.CheckInOptions{
		TriggerOptions: runtime.TriggerOptions{TriggerID: "ended", Model: gateway.model()},
		At:             commandAt, StartWithin: time.Second, Timeout: time.Minute,
	})
	if !errors.Is(err, runtime.ErrResponsibilityEnded) || w.ID != "" || len(gateway.requests()) != 0 {
		t.Fatalf("ended check-in = %+v, %v; requests = %d", w, err, len(gateway.requests()))
	}
	assertNoCheckInWork(t, rt, a.ID)
}

func TestCheckInRefusesBusyWorkspaceUntilExplicitResubmissionAndDedupesAcceptedID(t *testing.T) {
	clock := &vclock{now: commandAt.Add(-time.Second)}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	other := reopen(dataDir, workspace)
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	gateway := done(t)
	g := lifeNewGate()
	writerGateway := newScripted(t, lifeStep(g))
	var writer *lifeRun
	clock.onSleep = func(time.Time, time.Duration) {
		// The workspace must be available to a real run while the check-in waits.
		writer = lifeStart(t, other, runtime.Request{Prompt: lifeHold, Model: writerGateway.model()}, g)
	}
	opt := runtime.CheckInOptions{
		TriggerOptions: runtime.TriggerOptions{TriggerID: "stable", Model: gateway.model()},
		At:             commandAt, StartWithin: time.Second, Timeout: time.Minute,
	}
	w, _, err := rt.ScheduleCheckIn(t.Context(), r.ID, opt)
	if !errors.Is(err, runtime.ErrWorkspaceBusy) || w.ID != "stable" || w.RunID != "" || len(gateway.requests()) != 0 {
		t.Fatalf("busy check-in = %+v, %v; requests = %d", w, err, len(gateway.requests()))
	}
	if res, finishErr := writer.finish(t, g); finishErr != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("writer = %+v, %v", res, finishErr)
	}
	busy := inspectAssistant(t, other, a.ID).Responsibilities[0].Work
	if len(busy) != 1 || busy[0].ID != "stable" || busy[0].RunID != "" || len(gateway.requests()) != 0 {
		t.Fatalf("busy check-in ran without a new submission: %+v", busy)
	}

	clock.onSleep = nil
	opt.At = commandAt.Add(time.Second)
	w, _, err = rt.ScheduleCheckIn(t.Context(), r.ID, opt)
	if err != nil || w.RunID == "" || w.Outcome != "completed" {
		t.Fatalf("resubmitted check-in = %+v, %v", w, err)
	}
	opt.At = opt.At.Add(time.Second)
	resent, _, err := rt.ScheduleCheckIn(t.Context(), r.ID, opt)
	ref := lifeRefusal(t, err, runtime.RefusedDuplicate)
	if ref.RunID != w.RunID || resent.RunID != w.RunID || resent.ConversationID != w.ConversationID || len(gateway.requests()) != 1 {
		t.Fatalf("duplicate = %+v, %v; requests = %d", resent, err, len(gateway.requests()))
	}
}

func TestCheckInRunTimeoutStartsAtDispatch(t *testing.T) {
	clock := &vclock{now: commandAt.Add(-time.Hour)}
	const timeout = 30 * time.Second
	var dispatched, limit time.Time
	rt, _, _ := host(t, runtime.Seams{
		Now: clock.Now,
		Sleep: func(context.Context, time.Duration) {
			dispatched = time.Now()
			clock.set(commandAt)
		},
		WrapCall: func(runtime.ToolCall) runtime.ToolCall {
			return func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
				limit, _ = ctx.Deadline()
				return "healthy", nil
			}
		},
	})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "review the build")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("c1", "read", `{"path":"status"}`))
		}
		return answer("done")
	})
	w, _, err := rt.ScheduleCheckIn(t.Context(), r.ID, runtime.CheckInOptions{
		TriggerOptions: runtime.TriggerOptions{TriggerID: "bounded", Model: gateway.model()},
		At:             commandAt, StartWithin: time.Second, Timeout: timeout,
	})
	if err != nil || w.Outcome != "completed" || dispatched.IsZero() || limit.Before(dispatched.Add(timeout)) || limit.After(time.Now().Add(timeout)) {
		t.Fatalf("check-in = %+v, %v; run context deadline %v, dispatched %v", w, err, limit, dispatched)
	}
}

func assertNoCheckInWork(t *testing.T, rt *runtime.Runtime, assistantID string) {
	t.Helper()
	for _, r := range inspectAssistant(t, rt, assistantID).Responsibilities {
		if len(r.Work) != 0 {
			t.Errorf("responsibility %s has work: %+v", r.ID, r.Work)
		}
	}
}

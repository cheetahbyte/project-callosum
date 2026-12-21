package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func repeatOwner(dataDir, workspace string, gateway *scripted, seams runtime.Seams) *runtime.Runtime {
	model := gateway.model()
	env := map[string]string{"SOMA_URL": model.Endpoint, "SOMA_TOKEN": model.Token, "SOMA_UPSTREAM": model.Upstream, "SOMA_MODEL": model.Model}
	return runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: seams, Environment: func(key string) string { return env[key] }})
}

func mustRepeat(t *testing.T, rt *runtime.Runtime, id string) {
	t.Helper()
	if _, err := rt.Repeat(t.Context(), id, repeatEvery, repeatTimeout); err != nil {
		t.Fatal(err)
	}
}

func onlyRepeat(t *testing.T, rt *runtime.Runtime) runtime.RepeatSchedule {
	t.Helper()
	rows, err := rt.Repeats(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatalf("schedules = %+v, %v; want one", rows, err)
	}
	return rows[0]
}

func TestServeRepeatsUsesRealRuntimeTwiceWithFreshScopedMemoryAndAttribution(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	sibling := assign(t, rt, a.ID, "unrelated responsibility")
	remember(t, rt, a.ID, sibling.ID, "do not share sibling memory")
	remember(t, rt, a.ID, "", "assistant memory")
	gateway := done(t)
	mustRepeat(t, rt, r.ID)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	var started, completed []runtime.RepeatEvent
	var waiting bool
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		switch ev.Status {
		case "waiting":
			waiting = true
		case "started":
			if !waiting || !clock.Now().Equal(commandAt.Add(time.Duration(len(started)+1)*repeatEvery)) || len(gateway.requests()) != len(started) {
				t.Fatalf("started before waiting/due or after inference: %+v", ev)
			}
			started = append(started, ev)
		case "completed":
			completed = append(completed, ev)
			if len(completed) == 1 {
				remember(t, rt, a.ID, r.ID, "fresh scoped memory")
			} else {
				cancel()
			}
		}
	})
	if !errors.Is(err, context.Canceled) || len(started) != 2 || len(completed) != 2 || len(gateway.requests()) != 2 {
		t.Fatalf("serve = %v; started = %+v, completed = %+v, requests = %d", err, started, completed, len(gateway.requests()))
	}
	for i, ev := range completed {
		if ev.ResponsibilityID != r.ID || ev.RunID == "" || ev.TriggerID == "" || started[i].RunID != ev.RunID || started[i].TriggerID != ev.TriggerID {
			t.Fatalf("completed = %+v, started = %+v", ev, started[i])
		}
		rec, err := rt.RunRecord(t.Context(), ev.RunID)
		if err != nil || rec.ClientRequest != runtime.TriggerRequestPrefix+ev.TriggerID || rec.Outcome != "completed" || rec.ConversationID == "" {
			t.Fatalf("run record = %+v, %v", rec, err)
		}
		prompt := promptOf(gateway.requests()[i])
		if strings.Contains(prompt, "do not share sibling memory") || !strings.Contains(prompt, "assistant memory") ||
			!strings.Contains(prompt, "inspect the synthetic build") || strings.Contains(prompt, "fresh scoped memory") != (i == 1) {
			t.Errorf("unexpected memory/objective in run %d: %s", i, prompt)
		}
	}
	row := onlyRepeat(t, rt)
	if completed[0].TriggerID == completed[1].TriggerID || row.LastStatus != "completed" || row.LastTriggerID != completed[1].TriggerID || !row.NextAt.Equal(commandAt.Add(3*repeatEvery)) {
		t.Fatalf("last schedule = %+v, completed = %+v", row, completed)
	}
	work := inspectAssistant(t, rt, a.ID).Responsibilities
	for _, v := range work {
		if v.ID == r.ID && len(v.Work) == 2 && v.Work[0].AssistantID == a.ID && v.Work[0].ConversationID != "" && v.Work[1].ConversationID != "" {
			return
		}
	}
	t.Fatalf("attributed work missing: %+v", work)
}

func TestServeRepeatsDoesNotReplayAClaimLostBeforeTrigger(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	gateway := done(t)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep, Barrier: func(point string) {
		if point == "after-repeat-claim" {
			cancel() // Stop exactly after the claim commit, before trigger setup.
		}
	}})
	if err := owner.ServeRepeats(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	fresh := reopen(dataDir, workspace)
	lost := onlyRepeat(t, fresh)
	if lost.LastStatus != "pending" || lost.LastTriggerID == "" || !lost.NextAt.Equal(commandAt.Add(2*repeatEvery)) || len(gateway.requests()) != 0 {
		t.Fatalf("lost claim = %+v, requests = %d", lost, len(gateway.requests()))
	}
	if work := inspectAssistant(t, fresh, a.ID).Responsibilities[0].Work; len(work) != 1 || work[0].ID != lost.LastTriggerID || work[0].RunID != "" {
		t.Fatalf("lost work = %+v", work)
	}
	ctx, cancel = context.WithCancel(deadline(t))
	defer cancel()
	var finished runtime.RepeatEvent
	owner = repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		if ev.Status == "waiting" && len(gateway.requests()) != 0 {
			t.Fatal("replacement owner replayed the pending claim")
		}
		if ev.Status == "completed" {
			finished = ev
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || finished.TriggerID == "" || finished.TriggerID == lost.LastTriggerID || finished.RunID == "" || len(gateway.requests()) != 1 {
		t.Fatalf("restart = %+v, %v; requests = %d", finished, err, len(gateway.requests()))
	}
	if _, _, err := owner.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: lost.LastTriggerID}); !errors.Is(err, runtime.ErrTriggerReused) {
		t.Fatalf("explicit reuse of lost occurrence = %v", err)
	}
	if len(gateway.requests()) != 1 {
		t.Fatal("explicit reuse replayed the lost occurrence")
	}
}

func TestServeRepeatsSkipsMissedSlotsAtStartupAndAfterALiveClockJump(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	gateway := done(t)
	clock.set(commandAt.Add(5*repeatEvery + time.Second))
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	skips := 0
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		switch ev.Status {
		case "skipped":
			skips++
			want := commandAt.Add(time.Duration(2+4*skips) * repeatEvery)
			row := onlyRepeat(t, rt)
			if ev.TriggerID != "" || ev.RunID != "" || row.LastStatus != "skipped" || !row.NextAt.Equal(want) || len(gateway.requests()) != 0 {
				t.Fatalf("skip %d = %+v, schedule = %+v; want next %v, no requests", skips, ev, row, want)
			}
			assertNoCheckInWork(t, rt, a.ID)
		case "waiting":
			if skips == 1 {
				clock.set(commandAt.Add(9 * repeatEvery))
			}
		case "completed":
			if skips != 2 || !clock.Now().Equal(commandAt.Add(10*repeatEvery)) || len(gateway.requests()) != 1 {
				t.Fatalf("catch-up ran at %v after %d skips; %d requests", clock.Now(), skips, len(gateway.requests()))
			}
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(gateway.requests()) != 1 {
		t.Fatalf("serve = %v; requests = %d", err, len(gateway.requests()))
	}
}

func repeatReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("owner did not progress")
		var zero T
		return zero
	}
}

func TestServeRepeatsCompetingOwnersClaimOnce(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	gateway := done(t)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	ready := make(chan struct{}, 2)
	wake := make(chan struct{})
	claims := make(chan struct{}, 2)
	contenders := make(chan struct{}, 2)
	claimNow := make(chan struct{})
	finished := make(chan runtime.RepeatEvent, 2)
	stopped := make(chan error, 2)
	seams := runtime.Seams{Now: clock.Now, Sleep: func(ctx context.Context, _ time.Duration) {
		select {
		case ready <- struct{}{}:
		case <-ctx.Done():
			return
		}
		select {
		case <-wake:
		case <-ctx.Done():
		}
	}, Barrier: func(point string) {
		switch point {
		case "before-repeat-claim":
			contenders <- struct{}{}
			select {
			case <-claimNow:
			case <-ctx.Done():
			}
		case "after-repeat-claim":
			claims <- struct{}{}
		}
	}}
	for range 2 {
		owner := repeatOwner(dataDir, workspace, gateway, seams)
		go func() {
			stopped <- owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
				if ev.Status == "completed" {
					finished <- ev
				}
			})
		}()
	}
	for range 2 {
		repeatReceive(t, ready)
	}
	clock.set(commandAt.Add(repeatEvery))
	for range 2 {
		select {
		case wake <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for range 2 { // Both owners hold the same due snapshot before either can write.
		repeatReceive(t, contenders)
	}
	close(claimNow)
	for range 2 { // Both have attempted the claim and returned to sleep.
		repeatReceive(t, ready)
	}
	cancel()
	for range 2 {
		if err := repeatReceive(t, stopped); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if len(claims) != 1 || len(finished) != 1 || len(gateway.requests()) != 1 {
		t.Fatalf("claims = %d, completions = %d, requests = %d", len(claims), len(finished), len(gateway.requests()))
	}
	if row := onlyRepeat(t, rt); row.LastStatus != "completed" || row.LastTriggerID != (<-finished).TriggerID {
		t.Fatalf("schedule = %+v", row)
	}
}

func TestServeRepeatsSerializesAdmissionWithDisableAndEnd(t *testing.T) {
	for _, action := range []string{"unrepeat", "end"} {
		for _, barrier := range []string{"before-input", "after-input"} {
			t.Run(fmt.Sprintf("%s/%s", action, barrier), func(t *testing.T) {
				clock := &vclock{now: commandAt}
				rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
				a := createAssistant(t, rt, "ada")
				r := assign(t, rt, a.ID, "inspect the synthetic build")
				mustRepeat(t, rt, r.ID)
				gateway := done(t)
				ctx, cancel := context.WithCancel(deadline(t))
				defer cancel()
				owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep, Barrier: func(point string) {
					if point != barrier {
						return
					}
					client := reopen(dataDir, workspace)
					var err error
					if action == "end" {
						_, err = client.EndResponsibility(t.Context(), r.ID)
					} else {
						err = client.Unrepeat(t.Context(), r.ID)
					}
					if err != nil {
						t.Fatal(err)
					}
				}})
				var settled runtime.RepeatEvent
				err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
					if ev.Status != "waiting" && ev.Status != "started" {
						settled = ev
						cancel()
					}
				})
				if !errors.Is(err, context.Canceled) || settled.TriggerID == "" {
					t.Fatalf("serve = %v; settled = %+v", err, settled)
				}
				if barrier == "before-input" {
					if settled.RunID != "" || settled.Status == "completed" || len(gateway.requests()) != 0 {
						t.Fatalf("disabled/ended occurrence admitted: %+v", settled)
					}
				} else if settled.RunID == "" || settled.Status != "completed" || len(gateway.requests()) != 1 {
					t.Fatalf("accepted occurrence was interrupted: %+v", settled)
				}
				if rows, err := rt.Repeats(t.Context()); err != nil || len(rows) != 0 {
					t.Fatalf("schedule resurrected = %+v, %v", rows, err)
				}
			})
		}
	}
}

func TestServeRepeatsRefusesTheBusyWriterAndDoesNotRetry(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	gateway := done(t)
	gate := lifeNewGate()
	writerGateway := newScripted(t, lifeStep(gate))
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	var writer *lifeRun
	var skipped, completed runtime.RepeatEvent
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		switch ev.Status {
		case "waiting":
			if writer == nil {
				writer = lifeStart(t, reopen(dataDir, workspace), runtime.Request{Prompt: lifeHold, Model: writerGateway.model()}, gate)
			}
		case "skipped_busy":
			skipped = ev
			if _, err := writer.finish(t, gate); err != nil {
				t.Fatal(err)
			}
			if row := onlyRepeat(t, rt); row.LastStatus != "skipped_busy" || row.LastTriggerID != ev.TriggerID {
				t.Fatalf("busy schedule = %+v", row)
			}
		case "completed":
			completed = ev
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || skipped.RunID != "" || skipped.TriggerID == "" || completed.TriggerID == skipped.TriggerID ||
		completed.RunID == "" || len(gateway.requests()) != 1 {
		t.Fatalf("busy = %+v, completed = %+v, %v; requests = %d", skipped, completed, err, len(gateway.requests()))
	}
}

func TestServeRepeatsReportsProviderFailureAndContinues(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return "error:synthetic provider failure"
		}
		return answer("ok")
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	var failed, completed runtime.RepeatEvent
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		switch ev.Status {
		case "failed":
			failed = ev
		case "completed":
			completed = ev
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || failed.RunID == "" || completed.RunID == "" || failed.TriggerID == completed.TriggerID || len(gateway.requests()) != 2 {
		t.Fatalf("failed = %+v, completed = %+v, %v; requests = %d", failed, completed, err, len(gateway.requests()))
	}
}

func TestServeRepeatsCancelsAnAcceptedRunOnOwnerCancellation(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	gateway := newScripted(t, func(_ int, _ wire.Request) string {
		cancel()
		return answer("too late")
	})
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	var settled runtime.RepeatEvent
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		if ev.Status == "cancelled" {
			settled = ev
		}
	})
	if !errors.Is(err, context.Canceled) || settled.RunID == "" || len(gateway.requests()) != 1 {
		t.Fatalf("serve = %v, settled = %+v; requests = %d", err, settled, len(gateway.requests()))
	}
	if row := onlyRepeat(t, rt); row.LastStatus != "cancelled" || row.LastTriggerID != settled.TriggerID {
		t.Fatalf("cancelled schedule = %+v", row)
	}
	if rec, err := rt.RunRecord(t.Context(), settled.RunID); err != nil || rec.Outcome != "cancelled" {
		t.Fatalf("cancelled run = %+v, %v", rec, err)
	}
}

func TestServeRepeatsSeesNewAndRemovedSchedulesAndBoundsRunAtDispatch(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("c1", "read", `{"path":"synthetic-status"}`))
		}
		return answer("done")
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	var dispatched, toolDeadline time.Time
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{
		Now: clock.Now, Sleep: clock.Sleep,
		Barrier: func(point string) {
			if point == "after-repeat-claim" {
				dispatched = time.Now()
			}
		},
		WrapCall: func(runtime.ToolCall) runtime.ToolCall {
			return func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
				toolDeadline, _ = ctx.Deadline()
				return "healthy", nil
			}
		},
	})
	other := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: runtime.Seams{Now: clock.Now}})
	var finished runtime.RepeatEvent
	clock.onSleep = func(now time.Time, _ time.Duration) {
		switch {
		case now.Equal(commandAt):
			mustRepeat(t, other, r.ID) // Created after the owner already began waiting.
		case finished.RunID == "" && now.Equal(commandAt.Add(repeatEvery)):
			t.Fatal("an idle owner did not dispatch the schedule")
		case now.Equal(commandAt.Add(3 * repeatEvery)):
			cancel() // Enough time to have run a second slot, had it not been removed.
		}
	}
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		if ev.Status == "completed" {
			finished = ev
			if err := other.Unrepeat(t.Context(), r.ID); err != nil {
				t.Fatal(err)
			}
		}
	})
	if !errors.Is(err, context.Canceled) || finished.RunID == "" || len(gateway.requests()) != 2 || dispatched.IsZero() ||
		toolDeadline.Before(dispatched.Add(repeatTimeout)) || toolDeadline.After(time.Now().Add(repeatTimeout)) {
		t.Fatalf("serve = %v, event = %+v, requests = %d, dispatched = %v, deadline = %v", err, finished, len(gateway.requests()), dispatched, toolDeadline)
	}
}

func TestServeRepeatsNeverCatchesUpSlotsWhileItsOwnRunWasActive(t *testing.T) {
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect the synthetic build")
	mustRepeat(t, rt, r.ID)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			clock.set(commandAt.Add(2*repeatEvery + time.Second))
		}
		return answer("done")
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	owner := repeatOwner(dataDir, workspace, gateway, runtime.Seams{Now: clock.Now, Sleep: clock.Sleep})
	completions, skips := 0, 0
	err := owner.ServeRepeats(ctx, func(ev runtime.RepeatEvent) {
		switch ev.Status {
		case "skipped_busy":
			skips++
		case "completed":
			completions++
			if completions == 2 {
				if skips != 1 || !clock.Now().Equal(commandAt.Add(3*repeatEvery)) {
					t.Fatalf("dispatched at %v after %d busy skips; want third slot", clock.Now(), skips)
				}
				cancel()
			}
		}
	})
	if !errors.Is(err, context.Canceled) || len(gateway.requests()) != 2 {
		t.Fatalf("serve = %v; requests = %d", err, len(gateway.requests()))
	}
}

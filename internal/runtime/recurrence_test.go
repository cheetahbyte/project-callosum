package runtime_test

import (
	"errors"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const repeatEvery = 5 * time.Second
const repeatTimeout = 5 * time.Second

func TestRepeatPersistsScheduleWithoutPostponingAndScopesControlsToCheckout(t *testing.T) {
	ctx := t.Context()
	clock := &vclock{now: commandAt}
	rt, workspace, dataDir := host(t, runtime.Seams{Now: clock.Now})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "check the synthetic build")
	got, err := rt.Repeat(ctx, r.ID, repeatEvery, repeatTimeout)
	if err != nil || got.ResponsibilityID != r.ID || got.Every != repeatEvery || got.Timeout != repeatTimeout ||
		!got.NextAt.Equal(commandAt.Add(repeatEvery)) || got.LastTriggerID != "" || got.LastStatus != "" {
		t.Fatalf("saved schedule = %+v, %v", got, err)
	}
	clock.set(commandAt.Add(time.Second))
	fresh := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: runtime.Seams{Now: clock.Now}})
	if same, err := fresh.Repeat(ctx, r.ID, repeatEvery, repeatTimeout); err != nil || same != got {
		t.Fatalf("identical schedule = %+v, %v; want %+v", same, err, got)
	}
	if _, err := fresh.Repeat(ctx, r.ID, 10*time.Second, repeatTimeout); err == nil {
		t.Fatal("changed an active schedule")
	}
	foreign := reopen(dataDir, t.TempDir())
	if rows, err := foreign.Repeats(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("foreign schedules = %+v, %v", rows, err)
	}
	if _, err := foreign.Repeat(ctx, r.ID, repeatEvery, repeatTimeout); !errors.Is(err, runtime.ErrResponsibilityElsewhere) {
		t.Fatalf("foreign repeat = %v", err)
	}
	if err := foreign.Unrepeat(ctx, r.ID); !errors.Is(err, runtime.ErrResponsibilityElsewhere) {
		t.Fatalf("foreign unrepeat = %v", err)
	}
	if rows, err := fresh.Repeats(ctx); err != nil || len(rows) != 1 || rows[0] != got {
		t.Fatalf("reopened schedules = %+v, %v; want %+v", rows, err, got)
	}
	assertNoCheckInWork(t, fresh, a.ID)
	if err := fresh.Unrepeat(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if rows, err := rt.Repeats(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("disabled schedules = %+v, %v", rows, err)
	}
	if _, err := rt.Repeat(ctx, r.ID, 10*time.Second, repeatTimeout); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.EndResponsibility(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if rows, err := rt.Repeats(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("ended schedules = %+v, %v", rows, err)
	}
	if _, err := rt.Repeat(ctx, r.ID, repeatEvery, repeatTimeout); !errors.Is(err, runtime.ErrResponsibilityEnded) {
		t.Fatalf("repeat after end = %v", err)
	}
}

func TestRepeatRequiresExplicitCheckoutAndBoundedDurations(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "check the synthetic build")
	for _, d := range []time.Duration{-time.Second, 0, time.Nanosecond, 365 * 24 * time.Hour} {
		for _, pair := range [][2]time.Duration{{d, repeatTimeout}, {repeatEvery, d}} {
			_, err := rt.Repeat(t.Context(), r.ID, pair[0], pair[1])
			if _, ok := errors.AsType[*inference.InputError](err); !ok {
				t.Errorf("durations %v: got %v, want input error", pair, err)
			}
		}
	}
	for _, path := range []string{"", "."} {
		missing := reopen(dataDir, path)
		if _, err := missing.Repeat(t.Context(), r.ID, repeatEvery, repeatTimeout); !errors.Is(err, runtime.ErrWorkspaceUnresolved) {
			t.Errorf("repeat in %q = %v", path, err)
		}
		if _, err := missing.Repeats(t.Context()); !errors.Is(err, runtime.ErrWorkspaceUnresolved) {
			t.Errorf("repeats in %q = %v", path, err)
		}
		if err := missing.Unrepeat(t.Context(), r.ID); !errors.Is(err, runtime.ErrWorkspaceUnresolved) {
			t.Errorf("unrepeat in %q = %v", path, err)
		}
	}
}

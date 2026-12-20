package runtime_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestRecoverRecordsDeadRunsWithoutResumingAndSparesLiveOnes(t *testing.T) {
	crashing := runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(lifeCrash{})
		}
	}}
	crashed, workspace, dataDir := host(t, crashing)
	g := lifeNewGate()
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 1 {
			return calls(callBlock("l1", "list", `{"path":"."}`))
		}
		return lifeStep(g)(n, req)
	})

	// Another owner's run, in another workspace of the same data directory,
	// is live while the run below dies and the sweep runs. It starts first,
	// because every durable prompt sweeps before it is accepted.
	otherWorkspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner := runtime.New(runtime.Options{DataDir: dataDir, Workspace: otherWorkspace})
	live := lifeStart(t, owner, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	liveRun := live.seen.accepted(t).RunID

	var dead events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, runErr := crashed.Run(deadline(t), runtime.Request{Prompt: "list the files", Model: gateway.model()}, dead.observe)
		t.Fatalf("run returned %v instead of crashing", runErr)
	}()
	deadRun := dead.accepted(t).RunID

	sweeper := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	var seen events
	if err = sweeper.Recover(t.Context(), seen.observe); err != nil {
		t.Fatal(err)
	}
	recovered := seen.of(runtime.EventRecovered)
	if len(recovered) != 1 || recovered[0].RunID != deadRun || recovered[0].Recovery.Disposition != "interrupted" {
		t.Fatalf("recovered events = %+v, want only %s, interrupted", recovered, deadRun)
	}
	if got := seen.of(runtime.EventRecoveryFailed); len(got) != 0 {
		t.Errorf("recovery failures = %+v", got)
	}
	rec, err := sweeper.RunRecord(t.Context(), deadRun)
	if err != nil || rec.Recovery == nil || rec.Recovery.Disposition != "interrupted" || rec.Outcome != "" || rec.Live {
		t.Errorf("dead run after Recover: %+v, %v", rec, err)
	}
	if rec, err = sweeper.RunRecord(t.Context(), liveRun); err != nil || !rec.Live || rec.Recovery != nil || rec.Outcome != "" {
		t.Errorf("live run after Recover: live %v, recovery %+v, outcome %q, %v", rec.Live, rec.Recovery, rec.Outcome, err)
	}
	if got := len(gateway.requests()); got != 2 {
		t.Errorf("requests = %d, want the dead run's and the live run's only", got)
	}

	// The live run is not disturbed, and a second sweep finds nothing.
	res, err := live.finish(t, g)
	if err != nil || res.Text != "held done" {
		t.Fatalf("live run: %+v, %v", res, err)
	}
	var again events
	if err := sweeper.Recover(t.Context(), again.observe); err != nil || len(again.of(runtime.EventRecovered)) != 0 {
		t.Errorf("second Recover: %v, recovered %+v", err, again.of(runtime.EventRecovered))
	}
	if got := len(gateway.requests()); got != 2 {
		t.Errorf("requests = %d after the sweeps, want 2", got)
	}
}

func TestRecoverNeedsADataDirectory(t *testing.T) {
	rt := runtime.New(runtime.Options{Workspace: t.TempDir()})
	if err := rt.Recover(t.Context(), nil); !errors.Is(err, runtime.ErrNoDataDir) {
		t.Errorf("Recover = %v, want %v", err, runtime.ErrNoDataDir)
	}
}

func TestResentRequestIDWithOtherPromptIsReused(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	lifeComplete(t, rt, runtime.Request{Prompt: "say hi", Model: gateway.model(), RequestID: "client-request-8"})

	var seen events
	_, err := rt.Run(deadline(t), runtime.Request{Prompt: "say bye", Model: gateway.model(), RequestID: "client-request-8"}, seen.observe)
	if !errors.Is(err, runtime.ErrRequestReused) {
		t.Fatalf("resend with another prompt = %v, want %v", err, runtime.ErrRequestReused)
	}
	if got := len(gateway.requests()); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
	if got := seen.of(runtime.EventAccepted); len(got) != 0 {
		t.Errorf("a reused request ID was accepted: %+v", got)
	}
	if got, err := rt.Workspace(); err != nil || got != workspace {
		t.Errorf("Workspace = %q, %v; want %q", got, err, workspace)
	}
}

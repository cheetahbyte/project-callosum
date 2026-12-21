package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAssistantWatchEmitsEveryNewResultOnceInThisCheckout(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "private-objective")
	remember(t, rt, a.ID, "", "private-memory")
	other := reopen(dataDir, t.TempDir())
	foreign := assign(t, other, a.ID, "foreign-objective")
	gateway := done(t)
	trigger(t, rt, gateway, r.ID, "preexisting")

	alias := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	watch := startAssistantWatch(t, dataDir, alias)
	watch.scan(t) // A quiet scan must not replay old results or send inference.
	if got := watch.results(); len(got) != 0 || len(gateway.requests()) != 1 {
		t.Fatalf("quiet scan: results %v, requests %d", got, len(gateway.requests()))
	}

	writer := reopen(dataDir, workspace)
	one := trigger(t, writer, gateway, r.ID, "first-new")
	two := trigger(t, writer, gateway, r.ID, "second-new")
	trigger(t, other, gateway, foreign.ID, "foreign-new")
	watch.scan(t)
	assertAssistantResults(t, watch.results(), one, two)
	watch.scan(t)
	if got := watch.results(); len(got) != 0 || len(gateway.requests()) != 4 {
		t.Fatalf("repeat scan: results %v, requests %d; want no duplicates or extra requests", got, len(gateway.requests()))
	}
}

func TestAssistantWatchWaitsForSettlementAndDoesNotOwnTheRun(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "held objective")
	gateway := done(t)
	watch := startAssistantWatch(t, dataDir, workspace)
	unaccepted := assign(t, rt, a.ID, "will be refused while busy")

	runCtx, stopRun := context.WithCancel(deadline(t))
	accepted, release := make(chan struct{}), make(chan struct{})
	type ending struct {
		work runtime.AssistantWork
		err  error
	}
	finished := make(chan ending, 1)
	defer func() {
		stopRun()
		<-finished
	}()
	go func() {
		defer close(finished)
		work, _, err := rt.Trigger(runCtx, r.ID, runtime.TriggerOptions{
			TriggerID: "held", Model: gateway.model(), Observe: func(e runtime.Event) {
				if e.Kind == runtime.EventAccepted {
					close(accepted)
					select {
					case <-release:
					case <-runCtx.Done():
					}
				}
			},
		})
		finished <- ending{work, err}
	}()
	select {
	case <-accepted:
	case end := <-finished:
		t.Fatalf("held fixture ended before acceptance: %v", end.err)
	case <-runCtx.Done():
		t.Fatal("held fixture was not accepted")
	}
	if _, _, err := rt.Trigger(runCtx, unaccepted.ID, runtime.TriggerOptions{TriggerID: "refused", Model: gateway.model()}); !errors.Is(err, runtime.ErrWorkspaceBusy) {
		t.Fatalf("busy fixture: %v", err)
	}
	reconnect := startAssistantWatch(t, dataDir, workspace)
	watch.scan(t)
	if got := watch.results(); len(got) != 0 || len(gateway.requests()) != 0 {
		t.Fatalf("unsettled scan: results %v, requests %d", got, len(gateway.requests()))
	}

	// Cancel an idle observer while an independent run is still held.
	cancelled := startAssistantWatch(t, dataDir, workspace)
	cancelled.cancel()
	select {
	case err := <-cancelled.finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled watch = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("watch did not stop promptly")
	}
	close(release)
	select {
	case end := <-finished:
		if end.err != nil || end.work.Outcome != "completed" {
			t.Fatalf("watched work did not finish normally: %+v, %v", end.work, end.err)
		}
		watch.scan(t)
		assertAssistantResults(t, watch.results(), end.work)
	case <-runCtx.Done():
		t.Fatal("held fixture did not finish")
	}
	reconnect.scan(t)
	if got := reconnect.results(); len(got) != 0 || len(gateway.requests()) != 1 {
		t.Fatalf("reconnect replayed preexisting work or started inference: results %v, requests %d", got, len(gateway.requests()))
	}
}

func assertAssistantResults(t *testing.T, got []runtime.AssistantResult, want ...runtime.AssistantWork) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("results = %+v; want %d items", got, len(want))
	}
	for i, w := range want {
		if result := (runtime.AssistantResult{TriggerID: w.ID, AssistantID: w.AssistantID, ResponsibilityID: w.ResponsibilityID,
			RunID: w.RunID, ConversationID: w.ConversationID, Outcome: w.Outcome}); got[i] != result {
			t.Errorf("result %d = %+v; want %+v", i, got[i], result)
		}
	}
}

// Each return to idle proves that the last scan and all its delivery finished.
// This also gives fixtures an exact baseline without relying on sleeps.
type assistantWatchProbe struct {
	idle, tick chan struct{}
	observed   chan runtime.AssistantResult
	finished   chan error
	cancel     context.CancelFunc
}

func startAssistantWatch(t *testing.T, dataDir, workspace string) *assistantWatchProbe {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	p := &assistantWatchProbe{
		idle: make(chan struct{}), tick: make(chan struct{}), observed: make(chan runtime.AssistantResult, 16),
		finished: make(chan error, 1), cancel: cancel,
	}
	rt := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: runtime.Seams{
		Sleep: func(ctx context.Context, _ time.Duration) {
			select {
			case p.idle <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case <-p.tick:
			case <-ctx.Done():
			}
		},
	}})
	go func() {
		defer close(p.finished)
		p.finished <- rt.WatchAssistantResults(ctx, func(result runtime.AssistantResult) error {
			select {
			case p.observed <- result:
				return nil
			default:
				return errors.New("unexpectedly many results")
			}
		})
	}()
	t.Cleanup(func() {
		p.cancel()
		select {
		case err := <-p.finished:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("watch finished with %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("observer did not exit after cancellation")
		}
	})
	p.awaitIdle(t)
	return p
}

func (p *assistantWatchProbe) awaitIdle(t *testing.T) {
	t.Helper()
	select {
	case <-p.idle:
	case err := <-p.finished:
		t.Fatalf("watch returned before scanning: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not reach idle")
	}
}

func (p *assistantWatchProbe) scan(t *testing.T) {
	t.Helper()
	select {
	case p.tick <- struct{}{}:
	case err := <-p.finished:
		t.Fatalf("watch returned before tick: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not accept a tick")
	}
	p.awaitIdle(t)
}

func (p *assistantWatchProbe) results() []runtime.AssistantResult {
	var results []runtime.AssistantResult
	for {
		select {
		case result := <-p.observed:
			results = append(results, result)
		default:
			return results
		}
	}
}

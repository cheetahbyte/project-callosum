package subagent

import (
	"context"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

type delegationContextProvider func(context.Context, core.Request) (core.Message, error)

func (p delegationContextProvider) Stream(ctx context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	return p(ctx, req)
}

func startDelegationRun(t *testing.T, m *Manager, d Definition, p core.Provider) (*child, *runState) {
	t.Helper()
	log := session.Create(m.o.Config.Root, m.o.Cwd, m.o.ParentLog.ID())
	if err := log.Append(session.Entry{Kind: session.KindSubagent, Source: d.Name}); err != nil {
		t.Fatal(err)
	}
	c := &child{id: log.ID(), defName: d.Name, display: d.Name, path: log.Path(), canDelegate: d.Name == "lead"}
	l := launch{def: d, log: log, provider: p, pc: config.ProviderConfig{Name: "demo"}, info: config.ModelInfo{ID: "m"}}
	run, _, ok := m.start(context.Background(), c, l, "work", false)
	if !ok {
		t.Fatal("could not start run")
	}
	return c, run
}

func TestIndependentForegroundLeavesRunInParallel(t *testing.T) {
	m := delegationManager(t, 2)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	entered, release, done := make(chan struct{}, 2), make(chan struct{}), make(chan struct{}, 2)
	defer close(release)
	provider := delegationContextProvider(func(ctx context.Context, _ core.Request) (core.Message, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return core.Message{}, ctx.Err()
		}
		return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "leaf result"}}}, nil
	})
	// Each foreground call yields before starting, just as spawn does.
	for range 2 {
		go func() {
			leave := lead.delegates.yieldParent(context.Background())
			defer func() { leave(); done <- struct{}{} }()
			_, run := startDelegationRun(t, lead.delegates, m.o.Definitions[1], provider)
			final, v := lead.delegates.awaitForeground(context.Background(), run)
			if final != "leaf result" || v.status != statusCompleted {
				t.Errorf("foreground result=%q status=%s", final, v.status)
			}
		}()
	}
	awaitDelegation(t, entered)
	awaitDelegation(t, entered)
	// Both providers entered even though the lead originally held one of two slots.
	release <- struct{}{}
	release <- struct{}{}
	awaitDelegation(t, done)
	awaitDelegation(t, done)
}

func TestStoppingLeadCancelsOnlyItsSubtree(t *testing.T) {
	m := delegationManager(t, 8)
	entered := make(chan struct{}, 3)
	provider := delegationContextProvider(func(ctx context.Context, _ core.Request) (core.Message, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return core.Message{}, ctx.Err()
	})
	lead, leadRun := startDelegationRun(t, m, m.o.Definitions[0], provider)
	awaitDelegation(t, entered)
	_, leafRun := startDelegationRun(t, lead.delegates, m.o.Definitions[1], provider)
	awaitDelegation(t, entered)
	sibling, siblingRun := startDelegationRun(t, m, m.o.Definitions[1], provider)
	awaitDelegation(t, entered)
	if !m.Stop(lead.id) {
		t.Fatal("lead did not stop")
	}
	_, v := m.awaitForeground(context.Background(), leadRun)
	if v.status != statusStopped {
		t.Fatalf("lead status=%s", v.status)
	}
	_, v = lead.delegates.awaitForeground(context.Background(), leafRun)
	if v.status != statusStopped {
		t.Fatalf("leaf status=%s", v.status)
	}
	m.mu.Lock()
	siblingLive := live(sibling.status)
	m.mu.Unlock()
	if !siblingLive {
		t.Fatal("stopping lead cancelled unrelated sibling")
	}
	m.Stop(sibling.id)
	m.awaitForeground(context.Background(), siblingRun)
	if got := m.Running(); got != 0 {
		t.Fatalf("live runs=%d", got)
	}
}

func TestCancelledNestedWaitDoesNotLeakParentPermit(t *testing.T) {
	m := delegationManager(t, 1)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	ctx, cancel := context.WithCancel(context.Background())
	leave := lead.delegates.yieldParent(ctx)
	if !m.slots.tryAcquire() {
		t.Fatal("leaf did not get released permit")
	}
	cancel()
	leave()
	// The cancelled lead must not return a permit it no longer holds.
	lead.release(m.slots)
	if m.slots.tryAcquire() {
		t.Fatal("cancelled lead released a leaf's permit")
	}
	m.slots.release()
	if !m.slots.tryAcquire() {
		t.Fatal("permit leaked after cancelled wait")
	}
}

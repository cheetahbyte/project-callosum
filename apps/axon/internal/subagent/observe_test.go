package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cheetahbyte/axon/internal/core"
	"reflect"
	"sync"
	"testing"
)

type recorder struct {
	mu       sync.Mutex
	entries  []string
	launches []core.Launch
	signal   chan struct{}
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.entries = append(r.entries, s)
	r.mu.Unlock()
	if r.signal != nil {
		select {
		case r.signal <- struct{}{}:
		default:
		}
	}
}
func (r *recorder) Launched(l core.Launch) func(core.Outcome) {
	r.mu.Lock()
	r.launches = append(r.launches, l)
	r.entries = append(r.entries, fmt.Sprintf("launch %s %s %s", l.Command, l.Origin, l.Prefix))
	r.mu.Unlock()
	return func(o core.Outcome) { r.add(fmt.Sprintf("settle %s %s", l.Command, o.String())) }
}
func (r *recorder) Changed(path string) { r.add("changed " + path) }
func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.entries...)
}

type observeWriter struct{}

func (observeWriter) Spec() core.ToolSpec {
	return core.ToolSpec{Name: "edit", Schema: json.RawMessage(`{"type":"object"}`)}
}
func (observeWriter) Run(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
	return core.ToolResult{Change: &core.FileChange{Path: "/r/c", Written: "/r/c"}}
}

func testChildObservation(t *testing.T, delegated bool) {
	m := delegationManager(t, 8)
	rec := &recorder{}
	m.o.Observe = rec
	edited := make(chan struct{}, 1)
	m.o.Edited = func([]string) { edited <- struct{}{} }
	m.childTools["edit"] = observeWriter{}
	owner := m
	if delegated {
		d := m.o.Definitions[0]
		d.Tools = []string{"*"}
		lead := delegationChild(t, m, d, nil)
		owner = lead.delegates
	}
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	calls := 0
	var enteredOnce sync.Once
	provider := delegationContextProvider(func(ctx context.Context, _ core.Request) (core.Message, error) {
		calls++
		if calls == 1 {
			return core.Message{Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "c1", Name: "edit", Args: json.RawMessage(`{}`)}}}, nil
		}
		enteredOnce.Do(func() { close(entered) })
		select {
		case <-release:
			return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}, nil
		case <-ctx.Done():
			return core.Message{}, ctx.Err()
		}
	})
	_, run := startDelegationRun(t, owner, m.o.Definitions[1], provider)
	awaitDelegation(t, entered)
	if got := rec.snapshot(); !reflect.DeepEqual(got, []string{"changed /r/c"}) {
		t.Fatalf("while child runs: %q", got)
	}
	select {
	case <-edited:
		t.Fatal("Edited fired before child ended")
	default:
	}
	close(release)
	_, view := owner.awaitForeground(context.Background(), run)
	if view.status != statusCompleted {
		t.Fatalf("status %s", view.status)
	}
}
func TestChildObservationsReachObserverDuringRun(t *testing.T) { testChildObservation(t, false) }
func TestDelegatedLeafObservationsReachObserver(t *testing.T)  { testChildObservation(t, true) }

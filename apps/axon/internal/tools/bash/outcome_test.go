package bash_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/background"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools"
	_ "github.com/cheetahbyte/axon/internal/tools/bash"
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

func TestJobPathObservesLaunchAndSettlement(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir := t.TempDir()
	blobs := session.Create(t.TempDir(), dir, "").Blobs()
	m := background.New(background.Options{Cwd: dir, Blobs: blobs})
	defer m.Close()
	tool, ok := tools.Get("bash")
	if !ok {
		t.Fatal("bash not registered")
	}
	rec := &recorder{signal: make(chan struct{}, 1)}
	env := core.ToolEnv{Cwd: dir, Jobs: m, Observe: rec}
	r := tool.Run(context.Background(), env, []byte(`{"command":"exit 0","to_background_after":0}`))
	if r.IsError {
		t.Fatal(r)
	}
	want := []string{"launch exit 0 main ", "settle exit 0 exit 0"}
	if got := rec.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	rec = &recorder{signal: make(chan struct{}, 1)}
	env.Observe = rec
	r = tool.Run(context.Background(), env, []byte(`{"command":"sleep 0.2; exit 5","run_in_background":true}`))
	if r.IsError {
		t.Fatal(r)
	}
	got := rec.snapshot()
	if len(got) == 0 || got[0] != "launch sleep 0.2; exit 5 main " {
		t.Fatalf("launch at return: %q", got)
	}
	select {
	case <-rec.signal:
	case <-time.After(5 * time.Second):
		t.Fatal("settlement timed out")
	}
	want = []string{"launch sleep 0.2; exit 5 main ", "settle sleep 0.2; exit 5 exit 5"}
	if got = rec.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestToolOutcomeOnBothPaths(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	tool, ok := tools.Get("bash")
	if !ok {
		t.Fatal("bash not registered")
	}
	for _, jobs := range []bool{false, true} {
		for _, tc := range []struct {
			name, raw string
			want      core.Outcome
			cancel    bool
		}{
			{"zero", `{"command":"exit 0","to_background_after":0}`, core.Outcome{Kind: "exit", Code: 0}, false},
			{"nonzero", `{"command":"exit 3","to_background_after":0}`, core.Outcome{Kind: "exit", Code: 3}, false},
			{"signal", `{"command":"kill -TERM $$","to_background_after":0}`, core.Outcome{Kind: "signal"}, false},
			{"timeout", `{"command":"sleep 5","timeout":0.2,"to_background_after":0}`, core.Outcome{Kind: "timeout"}, false},
			{"cancel", `{"command":"sleep 5","to_background_after":0}`, core.Outcome{Kind: "cancelled"}, true},
		} {
			t.Run(tc.name+map[bool]string{true: "/jobs", false: "/direct"}[jobs], func(t *testing.T) {
				dir := t.TempDir()
				env := core.ToolEnv{Cwd: dir}
				if jobs {
					m := background.New(background.Options{Cwd: dir, Blobs: nil})
					defer m.Close()
					env.Jobs = m
				}
				ctx := context.Background()
				if tc.cancel {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					timer := time.AfterFunc(200*time.Millisecond, cancel)
					defer timer.Stop()
					defer cancel()
				}
				r := tool.Run(ctx, env, json.RawMessage(tc.raw))
				if r.Outcome == nil || *r.Outcome != tc.want {
					t.Fatalf("outcome = %+v, want %+v; result %+v", r.Outcome, tc.want, r)
				}
			})
		}
	}
	dir := t.TempDir()
	blobs := session.Create(t.TempDir(), dir, "").Blobs()
	m := background.New(background.Options{Cwd: dir, Blobs: blobs})
	defer m.Close()
	r := tool.Run(context.Background(), core.ToolEnv{Cwd: dir, Jobs: m}, json.RawMessage(`{"command":"sleep 5","run_in_background":true}`))
	if r.IsError || r.Outcome != nil {
		t.Fatalf("background result = %+v", r)
	}
}

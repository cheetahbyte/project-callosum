package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// siblingProvider asks for a blocked call and a quick one, then answers.
type siblingProvider struct {
	mu   sync.Mutex
	reqs []core.Request
}

func (p *siblingProvider) Stream(_ context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, req)
	if len(p.reqs) > 1 {
		return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}, nil
	}
	call := func(id, name string) core.Block {
		return core.Block{Type: core.BlockToolCall, CallID: id, Name: name, Args: json.RawMessage(`{}`)}
	}
	return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{call("slow1", "slow"), call("fast2", "fast")}}, nil
}

// toolResults is the call ID and text of each tool result in msgs, in order.
func toolResults(msgs []core.Message) []string {
	var out []string
	for _, m := range msgs {
		if m.Role == core.RoleTool {
			out = append(out, m.CallID+":"+m.Text())
		}
	}
	return out
}

func TestFinishedResultSurvivesWhileSiblingBlocks(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir, cwd := t.TempDir(), t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		log := session.Create(dir, cwd, "")
		release := make(chan struct{})
		// Unblock slow1 on every exit, so a failed check does not strand the run.
		releaseSlow := sync.OnceFunc(func() { close(release) })
		defer releaseSlow()
		p := &siblingProvider{}
		var (
			mu   sync.Mutex
			ends []string
		)
		a := New(Options{
			Log:      log,
			Provider: p,
			Tools: []core.Tool{
				funcTool{name: "slow", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
					<-release
					return core.ToolResult{Blocks: []core.Block{{Type: core.BlockText, Text: "slow ok"}}}
				}},
				funcTool{name: "fast", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
					return core.ToolResult{Blocks: []core.Block{{Type: core.BlockText, Text: "fast ok"}}}
				}},
			},
			Sink: queueSink(func(e core.Event) {
				if e.Kind == core.EvToolEnd {
					mu.Lock()
					ends = append(ends, e.Call.CallID)
					mu.Unlock()
				}
			}),
		})
		done := make(chan error, 1)
		go func() { done <- a.Run(context.Background(), userMessage("go")) }()

		// Every goroutine is now blocked: slow1 on release, the run on the
		// batch. fast2 has ended, so no append is in flight while the log is
		// reopened, which stands in for a process killed while slow1 runs.
		synctest.Wait()
		mid := reopenLog(t, log)
		got := toolResults(mid.Messages())
		if len(got) != 2 || !strings.HasPrefix(got[0], "slow1:") || !strings.Contains(got[0], "unknown") || got[1] != "fast2:fast ok" || !mid.Interrupted() {
			t.Fatalf("reopened mid-batch: %q, interrupted %v; want slow1 unknown, then fast2's result", got, mid.Interrupted())
		}
		mu.Lock()
		early := len(ends)
		mu.Unlock()
		if early != 0 {
			t.Fatalf("EvToolEnd for %d calls before the batch ended, want none", early)
		}

		releaseSlow()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		want := []string{"slow1:slow ok", "fast2:fast ok"}
		live, reopened := log.Messages(), reopenLog(t, log).Messages()
		if got := toolResults(live); !reflect.DeepEqual(got, want) {
			t.Fatalf("live results %q, want %q", got, want)
		}
		if !reflect.DeepEqual(live, reopened) {
			t.Fatalf("live and reopened contexts differ:\nlive %+v\nreopened %+v", live, reopened)
		}
		if got := toolResults(p.reqs[1].Messages); !reflect.DeepEqual(got, want) {
			t.Fatalf("the next request got results %q, want %q", got, want)
		}
		mu.Lock()
		defer mu.Unlock()
		if !reflect.DeepEqual(ends, []string{"slow1", "fast2"}) {
			t.Fatalf("EvToolEnd order %q, want call order", ends)
		}
	})
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// safeTool is a funcTool that opts in to replay.
type safeTool struct{ funcTool }

func (safeTool) ReplaySafe() bool { return true }

// scriptProvider answers the first request with calls, every later one with
// "done", and records each request.
type scriptProvider struct {
	mu    sync.Mutex
	calls []core.Block
	reqs  []core.Request
}

func (p *scriptProvider) Stream(_ context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, req)
	if len(p.reqs) == 1 && len(p.calls) > 0 {
		return core.Message{Role: core.RoleAssistant, Blocks: p.calls}, nil
	}
	return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}, nil
}

func toolCall(id, name string) core.Block {
	return core.Block{Type: core.BlockToolCall, CallID: id, Name: name, Args: json.RawMessage(`{}`)}
}

// crashedLog is a log whose process died while look1 and act2 ran: both
// intents are saved, neither result is; done3 finished first.
func crashedLog(t *testing.T) *session.Log {
	t.Helper()
	log := session.Create(t.TempDir(), t.TempDir(), "")
	user := userMessage("go")
	reply := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{toolCall("look1", "look"), toolCall("act2", "act"), toolCall("done3", "look")}}
	done := resultMessage(toolCall("done3", "look"), core.TextResult("saved"))
	for _, e := range []session.Entry{
		{Kind: session.KindMessage, Message: &user},
		{Kind: session.KindMessage, Message: &reply},
		{Kind: session.KindToolIntent, CallID: "look1", Text: "look", Replay: true},
		{Kind: session.KindToolIntent, CallID: "act2", Text: "act"},
		{Kind: session.KindToolIntent, CallID: "done3", Text: "look", Replay: true},
		{Kind: session.KindMessage, Message: &done},
	} {
		if err := log.AppendDurable(e); err != nil {
			t.Fatal(err)
		}
	}
	return reopenLog(t, log)
}

func countingTool(name string, safe bool, runs *atomic.Int32) core.Tool {
	f := funcTool{name: name, run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
		runs.Add(1)
		return core.TextResult(name + " ran")
	}}
	if safe {
		return safeTool{f}
	}
	return f
}

func TestContinueReplaysSavedAndCurrentlySafeCallsOnly(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, tc := range []struct {
		name     string
		safeNow  bool
		wantLook int32
		first    string
	}{
		{"still safe", true, 1, "look1:look ran"},
		{"no longer safe", false, 0, "look1:" + session.UnknownOutcomeText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AXON_HOME", t.TempDir())
			log := crashedLog(t)
			if !log.Interrupted() {
				t.Fatal("crashed log is not interrupted")
			}
			var look, act atomic.Int32
			p := &scriptProvider{}
			a := New(Options{Log: log, Provider: p, Tools: []core.Tool{countingTool("look", tc.safeNow, &look), countingTool("act", false, &act)}})
			if err := a.ContinueInterrupted(t.Context()); err != nil {
				t.Fatal(err)
			}
			if look.Load() != tc.wantLook || act.Load() != 0 {
				t.Fatalf("look ran %d times, act %d; want %d and 0", look.Load(), act.Load(), tc.wantLook)
			}
			want := []string{tc.first, "act2:" + session.UnknownOutcomeText, "done3:saved"}
			if len(p.reqs) != 1 {
				t.Fatalf("%d requests, want 1", len(p.reqs))
			}
			if got := toolResults(p.reqs[0].Messages); !reflect.DeepEqual(got, want) {
				t.Fatalf("request results %q, want %q", got, want)
			}
			again := reopenLog(t, log)
			if got := toolResults(again.Messages()); !reflect.DeepEqual(got, want) {
				t.Fatalf("reopened results %q, want %q (no duplicates)", got, want)
			}
			if again.Interrupted() || len(again.Replays()) != 0 {
				t.Fatalf("after continue: interrupted %v, replays %d", again.Interrupted(), len(again.Replays()))
			}
		})
	}
}

// blockHooks blocks every call through PreToolUse and counts the calls.
type blockHooks struct{ pre atomic.Int32 }

func (*blockHooks) UserPromptSubmit(context.Context, string) (string, []string) { return "", nil }
func (h *blockHooks) PreToolUse(context.Context, core.Block, json.RawMessage) ToolDecision {
	h.pre.Add(1)
	return ToolDecision{Block: "denied by policy"}
}
func (*blockHooks) PostToolUse(context.Context, core.Block, json.RawMessage, core.ToolResult) ToolDecision {
	return ToolDecision{}
}
func (*blockHooks) Stop(context.Context, string, bool) string { return "" }

func TestReplayGoesThroughPreToolUse(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := crashedLog(t)
	var look, act atomic.Int32
	h := &blockHooks{}
	p := &scriptProvider{}
	a := New(Options{Log: log, Provider: p, Hooks: h, Tools: []core.Tool{countingTool("look", true, &look), countingTool("act", false, &act)}})
	if err := a.ContinueInterrupted(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.pre.Load() != 1 || look.Load() != 0 {
		t.Fatalf("PreToolUse ran %d times, look %d; want the hook to see and block the replay", h.pre.Load(), look.Load())
	}
	if got := toolResults(p.reqs[0].Messages); got[0] != "look1:denied by policy" {
		t.Fatalf("replayed result %q, want the hook's block", got[0])
	}
}

func TestIntentIsSavedBeforeTheToolRuns(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	var seen string
	tool := funcTool{name: "act", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
		// What a crash at this point would leave behind.
		mid, err := session.Open(log.Path())
		if err != nil {
			return core.ErrorResult(err.Error())
		}
		seen = strings.Join(toolResults(mid.Messages()), ",")
		return core.TextResult("ok")
	}}
	p := &scriptProvider{calls: []core.Block{toolCall("a1", "act")}}
	if err := New(Options{Log: log, Provider: p, Tools: []core.Tool{tool}}).Run(t.Context(), userMessage("go")); err != nil {
		t.Fatal(err)
	}
	if seen != "a1:"+session.UnknownOutcomeText {
		t.Fatalf("mid-call reopen saw %q, want an unknown outcome for a1", seen)
	}
	data, err := os.ReadFile(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), `"kind":"tool_intent"`); n != 1 {
		t.Fatalf("%d intents saved, want 1", n)
	}
}

func TestIntentSaveFailureKeepsTheToolFromRunning(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	var runs atomic.Int32
	// The hook runs after the reply is saved and before the intent.
	h := &chmodHooks{path: func() string { return log.Path() }}
	p := &scriptProvider{calls: []core.Block{toolCall("a1", "act")}}
	err := New(Options{Log: log, Provider: p, Hooks: h, Tools: []core.Tool{countingTool("act", false, &runs)}}).Run(t.Context(), userMessage("go"))
	_ = os.Chmod(log.Path(), 0o600)
	if err == nil || runs.Load() != 0 {
		t.Fatalf("Run = %v with the tool run %d times; want an error and no run", err, runs.Load())
	}
}

// chmodHooks makes the log read-only in PreToolUse.
type chmodHooks struct {
	blockHooks
	path func() string
}

func (h *chmodHooks) PreToolUse(context.Context, core.Block, json.RawMessage) ToolDecision {
	_ = os.Chmod(h.path(), 0o400)
	return ToolDecision{}
}

func TestCancelCauseDecidesAbortOrInterruption(t *testing.T) {
	for _, tc := range []struct {
		cause       error
		interrupted bool
	}{{core.ErrAborted, false}, {nil, true}} {
		t.Run(map[bool]string{false: "abort", true: "shutdown"}[tc.interrupted], func(t *testing.T) {
			t.Setenv("AXON_HOME", t.TempDir())
			log := session.Create(t.TempDir(), t.TempDir(), "")
			ctx, cancel := context.WithCancelCause(context.Background())
			tool := funcTool{name: "wait", run: func(ctx context.Context, _ core.ToolEnv, _ json.RawMessage) core.ToolResult {
				cancel(tc.cause)
				<-ctx.Done()
				return core.ErrorResult("stopped")
			}}
			p := &scriptProvider{calls: []core.Block{toolCall("w1", "wait")}}
			err := New(Options{Log: log, Provider: p, Tools: []core.Tool{tool}}).Run(ctx, userMessage("go"))
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Run = %v, want context.Canceled", err)
			}
			r := reopenLog(t, log)
			if r.Interrupted() != tc.interrupted || r.Aborted() == tc.interrupted {
				t.Fatalf("reopened: interrupted %v, aborted %v", r.Interrupted(), r.Aborted())
			}
		})
	}
}

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sync"

	"github.com/cheetahbyte/axon/internal/tools"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// nestedRecords lists the tool_nested entries in the file of log as
// "id:intent" or "id:ok"/"id:error", in file order.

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

func nestedRecords(t *testing.T, log *session.Log) []string {
	t.Helper()
	h, err := session.OpenHistory(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	entries, _, err := h.Before(h.End(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Kind != session.KindToolNested {
			continue
		}
		state := "intent"
		if e.Passed != nil {
			state = map[bool]string{true: "ok", false: "error"}[*e.Passed]
		}
		out = append(out, e.Path+":"+state)
	}
	return out
}

func TestFileChangeObservedBeforeCallReturns(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, bad := range []bool{false, true} {
		rec := &recorder{}
		dir := t.TempDir()
		w := funcTool{name: "w", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
			return core.ToolResult{IsError: bad, Change: &core.FileChange{Path: "/r/a", Written: "/r/a"}}
		}}
		a := New(Options{Provider: &scriptProvider{calls: []core.Block{toolCall("c1", "w")}}, Tools: []core.Tool{w}, Log: session.Create(t.TempDir(), dir, ""), Env: core.ToolEnv{Cwd: dir, Observe: rec}, Sink: queueSink(func(e core.Event) {
			if e.Kind == core.EvToolEnd {
				rec.add("tool_end")
			}
		})})
		if err := a.Run(context.Background(), userMessage("go")); err != nil {
			t.Fatal(err)
		}
		want := []string{"changed /r/a", "tool_end"}
		if bad {
			want = []string{"tool_end"}
		}
		if got := rec.snapshot(); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q want %q", got, want)
		}
	}
}
func TestNestedCallObservationsArriveWhenTheyHappen(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	rec := &recorder{}
	dir := t.TempDir()
	var during []string
	w := funcTool{name: "w", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
		return core.ToolResult{Change: &core.FileChange{Path: "/r/a", Written: "/r/a"}}
	}}
	outer := funcTool{name: "outer", run: func(ctx context.Context, env core.ToolEnv, _ json.RawMessage) core.ToolResult {
		r := env.Nested.Call(ctx, "w", json.RawMessage(`{}`))
		during = rec.snapshot()
		return r
	}}
	a := New(Options{Provider: &scriptProvider{calls: []core.Block{toolCall("c1", "outer")}}, Tools: []core.Tool{outer, w}, Log: session.Create(t.TempDir(), dir, ""), Env: core.ToolEnv{Cwd: dir, Observe: rec}})
	if err := a.Run(context.Background(), userMessage("go")); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(during, []string{"changed /r/a"}) {
		t.Fatalf("during = %q", during)
	}
}

type rewriteHooks struct{ preHooks }

func (rewriteHooks) PreToolUse(context.Context, core.Block, json.RawMessage) ToolDecision {
	return ToolDecision{Args: json.RawMessage(`{"command":"true"}`)}
}
func TestHookRewrittenCommandIsTheCommandText(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	rec := &recorder{}
	dir := t.TempDir()
	bash, ok := tools.Get("bash")
	if !ok {
		t.Fatal("bash not registered")
	}
	call := toolCall("c1", "bash")
	call.Args = json.RawMessage(`{"command":"bun test"}`)
	a := New(Options{Provider: &scriptProvider{calls: []core.Block{call}}, Tools: []core.Tool{bash}, Log: session.Create(t.TempDir(), dir, ""), Hooks: rewriteHooks{}, Env: core.ToolEnv{Cwd: dir, Observe: rec}})
	if err := a.Run(context.Background(), userMessage("go")); err != nil {
		t.Fatal(err)
	}
	if got := rec.snapshot(); !reflect.DeepEqual(got, []string{"launch true main ", "settle true exit 0"}) {
		t.Fatalf("got %q", got)
	}
}

func TestNestedIntentIsSavedBeforeTheCallRuns(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	// The log file exists before the batch, as it does once a run started.
	if err := log.Append(session.Entry{Kind: session.KindCwd, Path: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	fastEnded := make(chan struct{})
	var seenByFast []string
	a := New(Options{
		Log: log,
		Tools: []core.Tool{
			funcTool{name: "slow", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
				<-release
				return core.TextResult("slow ok")
			}},
			funcTool{name: "fast", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
				seenByFast = nestedRecords(t, log)
				return core.TextResult("fast ok")
			}},
		},
		Sink: queueSink(func(e core.Event) {
			if e.Kind == core.EvToolEnd && e.Call.Name == "fast" {
				close(fastEnded)
			}
		}),
	})
	ctx := core.WithCall(context.Background(), "p")
	done := make(chan []core.ToolResult, 1)
	go func() {
		done <- a.CallBatch(ctx, []core.NestedCall{{Name: "slow", Args: json.RawMessage(`{}`)}, {Name: "fast", Args: json.RawMessage(`{}`)}}, 2)
	}()
	<-fastEnded

	if !slices.Contains(seenByFast, "p.2:intent") {
		t.Fatalf("fast ran with records %q, want its intent saved first", seenByFast)
	}
	// slow still blocks: reading the file now stands in for a crash.
	mid := nestedRecords(t, log)
	sort.Strings(mid)
	if want := []string{"p.1:intent", "p.2:intent", "p.2:ok"}; strings.Join(mid, " ") != strings.Join(want, " ") {
		t.Fatalf("records while slow blocks %q, want %q", mid, want)
	}

	close(release)
	<-done
	end := nestedRecords(t, log)
	if !slices.Contains(end, "p.1:ok") || len(end) != 4 {
		t.Fatalf("records after the batch %q, want both intents and outcomes", end)
	}
}

func TestNestedCallDoesNotRunWithoutItsIntent(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	if err := log.Append(session.Entry{Kind: session.KindCwd, Path: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(log.Path(), 0o400); err != nil {
		t.Fatal(err)
	}
	ran := false
	a := New(Options{Log: log, Tools: []core.Tool{funcTool{name: "write", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
		ran = true
		return core.TextResult("written")
	}}}})
	r := a.Call(core.WithCall(context.Background(), "p"), "write", json.RawMessage(`{}`))
	if ran || !r.IsError || len(r.Blocks) == 0 || !strings.Contains(r.Blocks[0].Text, "not run") {
		t.Fatalf("ran %v, result %+v; want the call refused unrun", ran, r)
	}
}

// preHooks blocks the calls named in block in PreToolUse.
type preHooks struct{ block string }

func (preHooks) UserPromptSubmit(context.Context, string) (string, []string) { return "", nil }
func (h preHooks) PreToolUse(_ context.Context, c core.Block, _ json.RawMessage) ToolDecision {
	if c.Name == h.block {
		return ToolDecision{Block: "denied"}
	}
	return ToolDecision{}
}
func (preHooks) PostToolUse(context.Context, core.Block, json.RawMessage, core.ToolResult) ToolDecision {
	return ToolDecision{}
}
func (preHooks) Stop(context.Context, string, bool) string { return "" }

func TestNestedIntentFollowsTheResolvedTool(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	if err := log.Append(session.Entry{Kind: session.KindCwd, Path: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	ok := func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult { return core.TextResult("ok") }
	resolved := map[string]core.Tool{
		"mcp":  funcTool{name: "mcp", run: ok},
		"look": safeTool{funcTool{name: "look", run: ok}},
	}
	a := New(Options{
		Log:     log,
		Hooks:   preHooks{block: "denied"},
		Tools:   []core.Tool{funcTool{name: "denied", run: ok}},
		Resolve: func(name string) (core.Tool, bool) { tool, found := resolved[name]; return tool, found },
	})
	ctx := core.WithCall(context.Background(), "p")
	for _, name := range []string{"missing", "denied", "look", "mcp"} {
		a.Call(ctx, name, json.RawMessage(`{}`))
	}
	// Unknown, blocked, and replay-safe calls save only their outcome; the
	// unsafe tool Resolve found saves an intent before it runs.
	want := "p.1:error p.2:error p.3:ok p.4:intent p.4:ok"
	if got := nestedRecords(t, log); strings.Join(got, " ") != want {
		t.Fatalf("records %q, want %q", got, want)
	}
}

func TestNestedCallRunsWithoutALog(t *testing.T) {
	a := New(Options{Tools: []core.Tool{funcTool{name: "write", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
		return core.TextResult("written")
	}}}})
	if r := a.Call(core.WithCall(context.Background(), "p"), "write", json.RawMessage(`{}`)); r.IsError {
		t.Fatalf("result %+v, want the call run", r)
	}
}

func TestNestedOutcomeSaveFailureReachesTheParent(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	if err := log.Append(session.Entry{Kind: session.KindCwd, Path: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	a := New(Options{Log: log, Tools: []core.Tool{funcTool{name: "write", run: func(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
		_ = os.Chmod(log.Path(), 0o400) // the log fails after the intent
		return core.TextResult("written")
	}}}})
	if r := a.Call(core.WithCall(context.Background(), "p"), "write", json.RawMessage(`{}`)); r.IsError {
		t.Fatalf("result %+v, want the tool's own result", r)
	}
	notes, _, _ := a.takeNested("p")
	if !strings.Contains(strings.Join(notes, "\n"), "could not record the end of nested call p.1") {
		t.Fatalf("parent context %q, want the failed save reported", notes)
	}
}

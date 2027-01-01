package rpc

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	_ "github.com/cheetahbyte/axon/internal/tools/edit"
	_ "github.com/cheetahbyte/axon/internal/tools/files"
)

func TestSessionRecordsRunOverRPC(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AXON_HOME", t.TempDir())
	root, cwd := t.TempDir(), t.TempDir()
	dir := filepath.Join(cwd, "docs/plans")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	plan := "### Task 1: one\n- [ ] Run `true`. Expected: passes\n"
	if err := os.WriteFile(filepath.Join(dir, "p.md"), []byte(plan), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "docs/plans/p.md"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "init"}} {
		c := exec.Command("git", args...)
		c.Dir = cwd
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", err, out)
		}
	}
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		return startSession(ctx, o)
	}, nil)
	ticked := strings.Replace(plan, "[ ]", "[x]", 1)
	params := fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"tool_call","call_id":"c1","name":"bash","args":{"command":"true"}}]},{"blocks":[{"type":"tool_call","call_id":"c2","name":"edit","args":{"path":"docs/plans/p.md","edits":[{"oldText":%q,"newText":%q}]}}]},{"blocks":[{"type":"text","text":"done"}]}]}}}`, root, plan, ticked)
	p.success(p.request("hello", params))
	p.success(p.request("set_model", `{"model":"scripted/offline"}`))
	p.success(p.request("prompt", `{"text":"do it"}`))
	p.notification("operation_started", nil)
	var records []map[string]any
	for {
		f := awaitDriver(t, p.out)
		if f["type"] == "operation_finished" {
			if f["outcome"] != "completed" {
				t.Fatal(f)
			}
			break
		}
		if f["kind"] == "run_record" {
			records = append(records, f["data"].(map[string]any)["record"].(map[string]any))
		}
	}
	if len(records) != 1 {
		t.Fatalf("records %+v", records)
	}
	r := records[0]
	steps := r["steps"].([]any)
	if r["check"].(map[string]any)["result"] != "none" || len(steps) != 1 || steps[0].(map[string]any)["state"] != "verified" || steps[0].(map[string]any)["command"].(map[string]any)["origin"] != "main" {
		t.Fatalf("record %+v", r)
	}
	p.shutdown()
}

func TestScriptedToolTurn(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	home, root, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	// A normal config.Load must fail before it can discover a catalog.
	if err := os.Mkdir(filepath.Join(home, "settings.json"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXON_HOME", home)
	if err := os.WriteFile(filepath.Join(cwd, "sample"), []byte("fixture content"), 0600); err != nil {
		t.Fatal(err)
	}
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		return startSession(ctx, o)
	}, nil)
	params := fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"thinking","text":"inspect"},{"type":"tool_call","call_id":"c1","name":"bash","args":{"command":"cat sample"}}],"usage":{"input":5}},{"blocks":[{"type":"text","text":"done"}],"usage":{"output":2,"cost":0.125}}]}}}`, root)
	hello := p.success(p.request("hello", params))
	if hello["state"].(map[string]any)["model"] != "scripted/offline" {
		t.Fatal(hello)
	}
	p.success(p.request("set_model", `{"model":"scripted/offline"}`))
	p.success(p.request("prompt", `{"text":"inspect the fixture"}`))
	p.notification("operation_started", nil)
	var kinds, deltas []string
	var liveMessages []map[string]any
	for {
		f := awaitDriver(t, p.out)
		if f["type"] == "operation_finished" {
			if f["outcome"] != "completed" {
				t.Fatal(f)
			}
			break
		}
		switch f["kind"] {
		case "delta":
			d := f["data"].(map[string]any)
			deltas = append(deltas, fmt.Sprint(d["kind"], ":", d["text"]))
		case "assistant", "tool_start", "tool_end":
			kinds = append(kinds, f["kind"].(string))
			if m, ok := f["data"].(map[string]any)["message"].(map[string]any); ok {
				liveMessages = append(liveMessages, m)
			}
		}
	}
	if !reflect.DeepEqual(kinds, []string{"assistant", "tool_start", "tool_end", "assistant"}) || !reflect.DeepEqual(deltas, []string{"thinking:inspect", "tool_call:bash", "text:done"}) {
		t.Fatalf("events %v, deltas %v", kinds, deltas)
	}
	entries := p.success(p.request("history_page", `{}`))["entries"].([]any)
	var messages []map[string]any
	for _, entry := range entries {
		if m, ok := entry.(map[string]any)["message"].(map[string]any); ok {
			messages = append(messages, m)
		}
	}
	if len(messages) != 4 || !reflect.DeepEqual(messages[1:], liveMessages) {
		t.Fatalf("history: %v", messages)
	}
	block := func(m map[string]any, i int) map[string]any { return m["blocks"].([]any)[i].(map[string]any) }
	call := block(messages[1], 1)
	result := messages[2]
	last := messages[3]
	if call["call_id"] != "c1" || call["args"].(map[string]any)["command"] != "cat sample" || result["role"] != "tool" || result["call_id"] != "c1" || result["is_error"] != false || !strings.Contains(block(result, 0)["text"].(string), "fixture content") || block(last, 0)["text"] != "done" || last["usage"].(map[string]any)["output"] != float64(2) {
		t.Fatal(messages)
	}
	usage := p.success(p.request("state", `{}`))["usage"].(map[string]any)
	if usage["cost"] != 0.125 || usage["input"] != float64(5) {
		t.Fatal(usage)
	}
	p.success(p.request("prompt", `{"text":"again"}`))
	for {
		f := awaitDriver(t, p.out)
		if f["type"] == "operation_finished" {
			if f["outcome"] != "failed" || !strings.Contains(fmt.Sprint(f["error"]), "exhausted") {
				t.Fatal(f)
			}
			break
		}
	}
	p.shutdown()
	if files, err := os.ReadDir(home); err != nil || len(files) != 1 || files[0].Name() != "settings.json" {
		t.Fatalf("unexpected AXON_HOME contents: %v (%v)", files, err)
	}
}

func TestScriptedCumulativeUsage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	for _, tc := range []struct {
		name          string
		first, second core.Usage
		valid         bool
	}{
		{"input", core.Usage{Input: math.MaxInt}, core.Usage{Input: 1}, false},
		{"output", core.Usage{Output: math.MaxInt}, core.Usage{Output: 1}, false},
		{"cache_read", core.Usage{CacheRead: math.MaxInt}, core.Usage{CacheRead: 1}, false},
		{"cache_write", core.Usage{CacheWrite: math.MaxInt}, core.Usage{CacheWrite: 1}, false},
		{"reasoning", core.Usage{Reasoning: math.MaxInt}, core.Usage{Reasoning: 1}, false},
		{"cost", core.Usage{Cost: math.MaxFloat64}, core.Usage{Cost: math.MaxFloat64}, false},
		{"at limit", core.Usage{Input: math.MaxInt - 1, Cost: math.MaxFloat64 / 2}, core.Usage{Input: 1, Cost: math.MaxFloat64 / 2}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := startupConfig{StorageDir: root}
			text := "ok"
			for _, u := range []core.Usage{tc.first, tc.second} {
				r := scriptReply{Blocks: []scriptBlock{{Type: "text", Text: &text}}}
				r.Usage = scriptUsage(u)
				c.ScriptedModel.Replies = append(c.ScriptedModel.Replies, r)
			}
			err := c.apply(t.Context(), &app.Options{})
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %t, apply returned %v", tc.valid, err)
			}
		})
	}
}

func TestInvalidScriptNeverOpens(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, test := range []struct{ block, code string }{
		{`{"type":"text","text":null}`, "handshake_required"}, {`{"type":"text","Text":"wrong case"}`, "handshake_required"},
		{`{"type":"image"}`, "startup_failed"}, {`{"type":"tool_call","call_id":"c","name":"read","args":[]}`, "startup_failed"},
	} {
		p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) {
			t.Error("opened session for invalid script")
			return nil, fmt.Errorf("invalid script")
		}, nil)
		p.code(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[%s]}]}}}`, t.TempDir(), test.block)), test.code)
		if err := awaitDriver(t, p.done); err == nil {
			t.Fatal("expected fatal error")
		}
	}
}

// storage_dir must be provisioned by the host: a missing one fails hello
// before discovery can create it or reach the endpoint.
func TestMissingStorageDirFailsStartup(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	soma := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("contacted endpoint: %s", r.URL)
	}))
	defer soma.Close()
	for _, selector := range []string{
		`"scripted_model":{"replies":[{"blocks":[{"type":"text","text":"x"}]}]}`,
		fmt.Sprintf(`"soma":{"endpoint":%q,"token":"fixture"},"models":["local/m"],"default_model":"local/m","default_thinking":"low"`, soma.URL),
	} {
		parent := t.TempDir()
		root := filepath.Join(parent, "missing")
		p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) {
			t.Error("opened session without storage_dir")
			return nil, fmt.Errorf("unexpected open")
		}, nil)
		p.code(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,%s}}`, root, selector)), "startup_failed")
		if awaitDriver(t, p.done) == nil {
			t.Fatal("expected startup error")
		}
		if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
			t.Fatalf("startup left %v (%v)", entries, err)
		}
	}
}

// The durability barrier stops at storage_dir, so ancestors that cannot be
// opened do not block a committed prompt.
func TestStorageDirUnderUnreadableAncestor(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	t.Setenv("AXON_HOME", t.TempDir())
	cwd, locked := t.TempDir(), t.TempDir()
	root := filepath.Join(locked, "root")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"text","text":"x"}]}]}}}`, root)))
	f := &frames{p: p}
	id := p.request("prompt", `{"text":"hi"}`)
	f.result(id)
	if c := f.event("committed"); c["request_id"] != float64(id) || c["entry_id"] == nil {
		t.Fatal(c)
	}
	if done := f.typ("operation_finished"); done["outcome"] != "completed" {
		t.Fatal(done)
	}
	p.shutdown()
}

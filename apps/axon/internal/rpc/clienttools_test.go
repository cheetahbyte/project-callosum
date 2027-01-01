package rpc

import (
	"context"
	"encoding/base64"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

// toolRequests keeps the tool names and the last message of each model request.
type toolRequests struct {
	next  core.Provider
	mu    sync.Mutex
	tools [][]string
	last  []core.Message
}

func (r *toolRequests) Stream(ctx context.Context, req core.Request, emit func(core.Delta)) (core.Message, error) {
	names := []string{}
	for _, t := range req.Tools {
		names = append(names, t.Name)
	}
	r.mu.Lock()
	r.tools, r.last = append(r.tools, names), append(r.last, req.Messages[len(req.Messages)-1])
	r.mu.Unlock()
	return r.next.Stream(ctx, req, emit)
}

const lookupSchema = `{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`

func declare(name string) string {
	return fmt.Sprintf(`{"name":%q,"description":"d","parameters":%s,"read_only":true}`, name, lookupSchema)
}

func startToolHost(t *testing.T, replies string) (*driverTest, *toolRequests) {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	cwd, store := t.TempDir(), t.TempDir()
	rec := &toolRequests{}
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = cwd
		rec.next = o.Provider
		o.Provider = rec
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]},"host":{"system":"BOT"}}}`, store, replies)))
	return p, rec
}

// until returns the frames up to and including the first of type kind.
func (p *driverTest) until(kind string) []map[string]any {
	p.t.Helper()
	var frames []map[string]any
	for {
		f := awaitDriver(p.t, p.out)
		frames = append(frames, f)
		if f["type"] == kind {
			return frames
		}
	}
}

func call(id, name, args string) string {
	return fmt.Sprintf(`{"blocks":[{"type":"tool_call","call_id":%q,"name":%q,"args":%s}]}`, id, name, args)
}

func text(s string) string { return fmt.Sprintf(`{"blocks":[{"type":"text","text":%q}]}`, s) }

// TestClientTools: a direct and a nested call reach the client with their
// arguments, and its text, image, and error results reach the model; a
// replacement during a call reaches the next request; zero built-ins leave
// nothing else callable.
func TestClientTools(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	script := "r = tools.lookup({\"q\": \"b\"})\nprint(r.error if hasattr(r, \"error\") else r)"
	p, rec := startToolHost(t, strings.Join([]string{
		call("c1", "lookup", `{"q":"a"}`),
		call("c2", "codemode", fmt.Sprintf(`{"code":%q}`, script)),
		text("done"),
		call("c3", "context_recall", `{"handle":"x"}`),
		call("c4", "lookup", `{"q":"removed"}`),
		call("c5", "other", `{"q":"new"}`),
		call("c6", "save", `{"q":"w"}`),
		text("second"),
	}, ","))
	p.success(p.request("set_tools", fmt.Sprintf(`{"builtins":["codemode"],"tools":[%s,%s]}`, declare("lookup"), declare("shot"))))
	p.success(p.request("prompt", `{"text":"go"}`))

	frames := p.until("client_tool_call")
	c := frames[len(frames)-1]
	if c["name"] != "lookup" || c["call_id"] != "c1" || len(c["id"].(string)) != 32 || c["operation_id"] != "op1" || !reflect.DeepEqual(c["arguments"], map[string]any{"q": "a"}) {
		t.Fatal(c)
	}
	// Replaced while the call is outstanding: the next request offers extra.
	p.success(p.request("set_tools", fmt.Sprintf(`{"builtins":["codemode"],"tools":[%s,%s,%s]}`, declare("lookup"), declare("shot"), declare("extra"))))
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nimage"))
	p.code(p.request("client_tool_result", fmt.Sprintf(`{"operation_id":"op9","id":%q,"content":[]}`, c["id"])), "stale_tool_call")
	p.success(p.request("client_tool_result", fmt.Sprintf(`{"operation_id":"op1","id":%q,"content":[{"type":"text","text":"A"},{"type":"image","name":"s.png","data":%q}]}`, c["id"], png)))

	frames = p.until("client_tool_call")
	c = frames[len(frames)-1]
	if c["name"] != "lookup" || c["call_id"] != "c2.1" || !reflect.DeepEqual(c["arguments"], map[string]any{"q": "b"}) {
		t.Fatal(c)
	}
	var nestedStart bool
	for _, f := range frames {
		if f["kind"] == "tool_start" && f["data"].(map[string]any)["parent_call_id"] == "c2" {
			nestedStart = true
		}
	}
	if !nestedStart {
		t.Fatal("no nested tool_start under c2", frames)
	}
	nestedID := c["id"]
	p.success(p.request("client_tool_result", fmt.Sprintf(`{"operation_id":"op1","id":%q,"content":[{"type":"text","text":"B-FAILED"}],"is_error":true}`, nestedID)))
	if f := p.until("operation_finished"); f[len(f)-1]["outcome"] != "completed" {
		t.Fatal(f)
	}
	p.code(p.request("client_tool_result", fmt.Sprintf(`{"operation_id":"op1","id":%q,"content":[]}`, nestedID)), "stale_tool_call")

	writer := strings.Replace(declare("save"), `"read_only":true`, `"read_only":false`, 1)
	p.success(p.request("set_tools", fmt.Sprintf(`{"builtins":[],"tools":[%s,%s]}`, declare("other"), writer)))
	p.success(p.request("set_read_only", `{"read_only":true}`))
	p.success(p.request("prompt", `{"text":"again"}`))
	frames = p.until("client_tool_call")
	if c = frames[len(frames)-1]; c["name"] != "other" || c["call_id"] != "c5" {
		t.Fatal(c)
	}
	p.success(p.request("client_tool_result", fmt.Sprintf(`{"operation_id":"op2","id":%q,"content":[{"type":"text","text":"NEW"}]}`, c["id"])))
	frames = p.until("operation_finished")
	if frames[len(frames)-1]["outcome"] != "completed" {
		t.Fatal(frames)
	}
	for _, f := range frames {
		if f["type"] == "client_tool_call" {
			t.Fatal("read-only mode forwarded a writing tool", f)
		}
	}
	p.shutdown()

	want := [][]string{
		{"codemode", "lookup", "shot"},
		{"codemode", "extra", "lookup", "shot"},
		{"codemode", "extra", "lookup", "shot"},
		{"other", "save"},
		{"other", "save"},
		{"other", "save"},
		{"other", "save"},
		{"other", "save"},
	}
	if !reflect.DeepEqual(rec.tools, want) {
		t.Fatalf("tools %v, want %v", rec.tools, want)
	}
	direct := rec.last[1]
	if direct.CallID != "c1" || direct.IsError || len(direct.Blocks) != 2 || direct.Blocks[0].Text != "A" || direct.Blocks[1].Type != core.BlockImage || direct.Blocks[1].MIME != "image/png" {
		t.Fatalf("direct result %+v", direct)
	}
	if nested := rec.last[2]; nested.CallID != "c2" || !strings.Contains(nested.Text(), "B-FAILED") {
		t.Fatalf("nested result %+v", nested)
	}
	if hidden := rec.last[4]; !hidden.IsError || !strings.Contains(hidden.Text(), "Tool context_recall not found") {
		t.Fatalf("hidden built-in %+v", hidden)
	}
	if removed := rec.last[5]; !removed.IsError || !strings.Contains(removed.Text(), "Tool lookup not found") {
		t.Fatalf("removed tool %+v", removed)
	}
	if added := rec.last[6]; added.IsError || added.Text() != "NEW" {
		t.Fatalf("added tool %+v", added)
	}
	if refused := rec.last[7]; !refused.IsError || !strings.Contains(refused.Text(), "Read-only mode is on") {
		t.Fatalf("writing tool in read-only mode %+v", refused)
	}
}

func TestClientToolsRejected(t *testing.T) {
	p, _ := startToolHost(t, text("x"))
	for _, params := range []string{
		`{"builtins":["bash"],"tools":[]}`,
		`{"builtins":["codemode","codemode"],"tools":[]}`,
		fmt.Sprintf(`{"builtins":[],"tools":[%s,%s]}`, declare("a"), declare("a")),
		fmt.Sprintf(`{"builtins":[],"tools":[%s]}`, declare("codemode")),
		fmt.Sprintf(`{"builtins":[],"tools":[%s]}`, declare("write")),
		fmt.Sprintf(`{"builtins":[],"tools":[%s]}`, declare("bad-name")),
		fmt.Sprintf(`{"builtins":[],"tools":[%s]}`, declare("mcp__x__y")),
		schemaDecl(`{"type":"string"}`),
		schemaDecl(`{"type":["object","null"]}`),
		schemaDecl(`{"type":"object","properties":{"q":{"type":"null"}}}`),
		schemaDecl(`{"type":"object","properties":{"q":{"type":"array","items":{"type":"date"}}}}`),
		schemaDecl(`{"type":"object","required":"q"}`),
		schemaDecl(`{"type":"object","properties":[]}`),
		`{"tools":[]}`,
	} {
		p.code(p.request("set_tools", params), "invalid_params")
	}
	p.success(p.request("set_tools", schemaDecl(`{"type":"object","properties":{"q":{"type":"string","minLength":1}},"anyOf":[]}`)))
	p.code(p.request("client_tool_result", `{"operation_id":"op1","id":"t1","content":[]}`), "stale_tool_call")
	p.shutdown()

	// Outside host mode.
	p = runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd = t.TempDir()
		return startSession(ctx, o)
	}, nil)
	p.success(p.request("hello", fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[%s]}}}`, t.TempDir(), text("x"))))
	p.code(p.request("set_tools", `{"builtins":[],"tools":[]}`), "invalid_params")
	p.shutdown()
}

// TestClientToolCancel: abort and EOF while a client call is outstanding send
// one cancellation, the operation ends aborted, and a result after the abort,
// even one read right behind it, is stale and never reaches the model.
func TestClientToolCancel(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, mode := range []string{"abort", "eof", "race"} {
		p, rec := startToolHost(t, strings.Join([]string{call("c1", "lookup", `{"q":"a"}`), text("unused")}, ","))
		p.success(p.request("set_tools", fmt.Sprintf(`{"builtins":[],"tools":[%s]}`, declare("lookup"))))
		p.success(p.request("prompt", `{"text":"go"}`))
		frames := p.until("client_tool_call")
		id := frames[len(frames)-1]["id"]
		late := fmt.Sprintf(`{"operation_id":"op1","id":%q,"content":[{"type":"text","text":"late"}]}`, id)
		var resultID int64
		switch mode {
		case "eof":
			close(p.in)
		case "abort":
			p.success(p.request("abort", `{"operation_id":"op1"}`))
		case "race":
			// The dispatcher reads the result only after the abort cancelled the
			// call, possibly before the waiter withdrew it.
			p.request("abort", `{"operation_id":"op1"}`)
			resultID = p.request("client_tool_result", late)
		}
		cancelled := 0
		var last map[string]any
		for last == nil || last["type"] != "operation_finished" || resultID != 0 {
			f := awaitDriver(t, p.out)
			switch {
			case f["type"] == "client_tool_cancelled":
				cancelled++
				if f["id"] != id || f["operation_id"] != "op1" {
					t.Fatal(f)
				}
			case resultID != 0 && f["id"] == float64(resultID):
				if e, _ := f["error"].(map[string]any); e["code"] != "stale_tool_call" {
					t.Fatalf("result after abort: %v", f)
				}
				resultID = 0
				continue
			}
			last = f
		}
		if cancelled != 1 || last["outcome"] != "aborted" {
			t.Fatalf("%s: cancelled %d, last %v", mode, cancelled, last)
		}
		if mode == "eof" {
			p.exit(nil)
		} else {
			p.code(p.request("client_tool_result", late), "stale_tool_call")
			p.shutdown()
		}
		if len(rec.tools) != 1 {
			t.Fatalf("%s: %d requests", mode, len(rec.tools))
		}
	}
}

func schemaDecl(schema string) string {
	return fmt.Sprintf(`{"builtins":[],"tools":[{"name":"a","description":"d","parameters":%s,"read_only":true}]}`, schema)
}

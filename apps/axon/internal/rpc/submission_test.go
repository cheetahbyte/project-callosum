package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// frames finds output in any order, keeping what it skips for later finds.
type frames struct {
	p       *driverTest
	backlog []map[string]interface{}
}

func (f *frames) find(match func(map[string]interface{}) bool) map[string]interface{} {
	f.p.t.Helper()
	for i, fr := range f.backlog {
		if match(fr) {
			f.backlog = append(f.backlog[:i], f.backlog[i+1:]...)
			return fr
		}
	}
	for {
		fr := awaitDriver(f.p.t, f.p.out)
		if match(fr) {
			return fr
		}
		f.backlog = append(f.backlog, fr)
	}
}

func (f *frames) reply(id int64) map[string]interface{} {
	return f.find(func(fr map[string]interface{}) bool { return fr["id"] == float64(id) })
}

func (f *frames) result(id int64) map[string]interface{} {
	f.p.t.Helper()
	fr := f.reply(id)
	r, ok := fr["result"].(map[string]interface{})
	if !ok {
		f.p.t.Fatalf("reply to %d: %v", id, fr)
	}
	return r
}

func (f *frames) code(id int64, code string) {
	f.p.t.Helper()
	if e, _ := f.reply(id)["error"].(map[string]interface{}); e["code"] != code {
		f.p.t.Fatalf("reply to %d: error %v, want %s", id, e, code)
	}
}

// event returns the data of the next event of kind.
func (f *frames) event(kind string) map[string]interface{} {
	fr := f.find(func(fr map[string]interface{}) bool { return fr["type"] == "event" && fr["kind"] == kind })
	return fr["data"].(map[string]interface{})
}

func (f *frames) typ(t string) map[string]interface{} {
	return f.find(func(fr map[string]interface{}) bool { return fr["type"] == t })
}

// gateProvider blocks every request until release is closed or the request is canceled.
type gateProvider struct {
	started chan struct{}
	release chan struct{}
}

func (g gateProvider) Stream(ctx context.Context, _ core.Request, _ func(core.Delta)) (core.Message, error) {
	select {
	case g.started <- struct{}{}:
	default:
	}
	select {
	case <-g.release:
	case <-ctx.Done():
		return core.Message{}, ctx.Err()
	}
	return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "ok"}}}, nil
}

// submissionDriver runs a real agent with p on log, or on a new log when nil.
func submissionDriver(t *testing.T, log *session.Log, p core.Provider, tools ...core.Tool) (*driverTest, *sessionRuntime) {
	s := newDriverRuntime(t)
	if log != nil {
		s.Log = log
	}
	return runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		s.Agent = agent.New(agent.Options{Log: s.Log, Provider: p, Tools: tools, Sink: o.Sink})
		s.run = s.Agent.RunQueued
		return s, nil
	}, nil), s
}

func userTexts(t *testing.T, path string) []string {
	t.Helper()
	l, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range l.Messages() {
		if m.Role == core.RoleUser {
			out = append(out, m.Text())
		}
	}
	return out
}

func TestDriverKeyedSubmissions(t *testing.T) {
	g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
	p, s := submissionDriver(t, nil, g)
	p.hello()
	f := &frames{p: p}

	id := p.request("prompt", `{"text":"hi","key":"k"}`)
	op := f.result(id)["operation_id"].(string)
	committed := f.event("committed")
	entry, _ := committed["entry_id"].(string)
	if committed["request_id"] != float64(id) || entry == "" {
		t.Fatalf("committed = %v", committed)
	}
	<-g.started

	// Committed keys answer before busy; pending keys are refused once, whatever the method.
	dup := f.result(p.request("prompt", `{"text":"again","key":"k"}`))
	if dup["duplicate"] != true || dup["entry_id"] != entry {
		t.Fatalf("duplicate prompt = %v", dup)
	}
	f.code(p.request("prompt", `{"text":"other"}`), "busy")
	f.code(p.request("prompt", `{"text":"x","key":""}`), "invalid_params")
	steer := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"more","key":"s"}`, op))
	if r := f.result(steer); len(r) != 0 {
		t.Fatalf("steer acceptance = %v", r)
	}
	f.code(p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"more","key":"s"}`, op)), "submission_pending")
	f.code(p.request("prompt", `{"text":"more","key":"s"}`), "submission_pending")

	close(g.release)
	delivered := f.event("delivered")
	steerEntry, _ := delivered["entry_id"].(string)
	if delivered["request_id"] != float64(steer) || steerEntry == "" {
		t.Fatalf("delivered = %v", delivered)
	}
	if fin := f.typ("operation_finished"); fin["outcome"] != "completed" {
		t.Fatalf("finished = %v", fin)
	}
	// After the operation, a retried steer still finds its entry instead of stale_operation.
	dup = f.result(p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"more","key":"s"}`, op)))
	if dup["duplicate"] != true || dup["entry_id"] != steerEntry {
		t.Fatalf("duplicate steer = %v", dup)
	}
	p.success(p.request("shutdown", `{}`))
	p.exit(nil)

	l, err := session.Open(s.Log.Path())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"k": entry, "s": steerEntry} {
		if r, existing, err := l.ReserveSubmission(key); r != nil || existing != want || err != nil {
			t.Fatalf("reopened %q: %v %q %v, want %q", key, r, existing, err, want)
		}
	}
	if got := userTexts(t, s.Log.Path()); len(got) != 2 || got[0] != "hi" || got[1] != "more" {
		t.Fatalf("user messages = %q", got)
	}
}

func TestDriverDroppedSubmissionsRelease(t *testing.T) {
	g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
	p, s := submissionDriver(t, nil, g)
	p.hello()
	f := &frames{p: p}

	// An unkeyed prompt still gets a durable acknowledgement.
	id := p.request("prompt", `{"text":"hi"}`)
	op := f.result(id)["operation_id"].(string)
	if c := f.event("committed"); c["request_id"] != float64(id) || c["entry_id"] == nil {
		t.Fatalf("committed = %v", c)
	}
	<-g.started
	steer := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"lost","key":"q"}`, op))
	f.result(steer)
	f.result(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
	fin := f.typ("operation_finished")
	if ids, _ := fin["undelivered_request_ids"].([]interface{}); fin["outcome"] != "aborted" || len(ids) != 1 || ids[0] != float64(steer) {
		t.Fatalf("finished = %v", fin)
	}

	// The aborted key is free again; take_queued frees its inputs too.
	id = p.request("prompt", `{"text":"retry","key":"q"}`)
	op = f.result(id)["operation_id"].(string)
	f.event("committed")
	<-g.started
	f.result(p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"taken","key":"t"}`, op)))
	f.result(p.request("take_queued", fmt.Sprintf(`{"operation_id":%q}`, op)))
	f.result(p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"kept","key":"t"}`, op)))
	close(g.release)
	if d := f.event("delivered"); d["text"] != "kept" {
		t.Fatalf("delivered = %v", d)
	}
	f.typ("operation_finished")
	p.success(p.request("shutdown", `{}`))
	p.exit(nil)
	if got := userTexts(t, s.Log.Path()); len(got) != 3 || got[1] != "retry" || got[2] != "kept" {
		t.Fatalf("user messages = %q", got)
	}
}

type countTool struct{ runs *int }

func (countTool) Spec() core.ToolSpec { return core.ToolSpec{Name: "t"} }
func (c countTool) Run(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
	*c.runs++
	return core.ToolResult{Blocks: []core.Block{{Type: core.BlockText, Text: "ran"}}}
}

func TestDriverContinueInterrupted(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	call := core.Block{Type: core.BlockToolCall, CallID: "c1", Name: "t", Args: json.RawMessage(`{}`)}
	for _, m := range []core.Message{
		{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "hi"}}},
		{Role: core.RoleAssistant, Blocks: []core.Block{call}},
	} {
		if err := log.Append(session.Entry{Kind: session.KindMessage, Message: &m}); err != nil {
			t.Fatal(err)
		}
	}
	log, err := session.Open(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
	close(g.release)
	p, _ := submissionDriver(t, log, g, countTool{&runs})
	if state := p.hello()["state"].(map[string]interface{}); state["interrupted"] != true {
		t.Fatalf("hello state = %v", state)
	}
	f := &frames{p: p}
	id := p.request("continue", `{}`)
	f.result(id)
	if st := f.typ("operation_started"); st["kind"] != "continuation" || st["request_id"] != float64(id) {
		t.Fatalf("started = %v", st)
	}
	if fin := f.typ("operation_finished"); fin["outcome"] != "completed" {
		t.Fatalf("finished = %v", fin)
	}
	if st := f.result(p.request("state", `{}`)); st["interrupted"] != false {
		t.Fatalf("state = %v", st)
	}
	f.code(p.request("continue", `{}`), "not_interrupted")
	p.success(p.request("shutdown", `{}`))
	p.exit(nil)

	l, err := session.Open(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	results := 0
	for _, m := range l.Messages() {
		if m.Role == core.RoleTool && m.CallID == "c1" {
			results++
		}
	}
	msgs := l.Messages()
	if runs != 0 || results != 1 || l.Interrupted() || len(userTexts(t, log.Path())) != 1 || msgs[len(msgs)-1].Text() != "ok" {
		t.Fatalf("runs %d, results %d, interrupted %v, messages %+v", runs, results, l.Interrupted(), msgs)
	}
}

// Package rpc implements Axon's runtime client and server protocol.
package rpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"reflect"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// stepProvider records every request and answers request n with
// replies[n] after one receive from release.
type stepProvider struct {
	mu      sync.Mutex
	seen    [][]core.Message
	replies []core.Message
	started chan struct{}
	release chan struct{}
}

func newStepper(replies ...core.Message) *stepProvider {
	return &stepProvider{replies: replies, started: make(chan struct{}, 8), release: make(chan struct{}, 8)}
}

func (s *stepProvider) Stream(ctx context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	s.mu.Lock()
	s.seen = append(s.seen, req.Messages)
	n := len(s.seen)
	s.mu.Unlock()
	s.started <- struct{}{}
	select {
	case <-s.release:
	case <-ctx.Done():
		return core.Message{}, ctx.Err()
	}
	return s.replies[n-1], nil
}

func (s *stepProvider) requests() [][]core.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen
}

func pngData(t *testing.T) string {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func textReply(text string) core.Message {
	return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}
}

func hasUserText(msgs []core.Message, text string) bool {
	for _, m := range msgs {
		if m.Role == core.RoleUser && m.Text() == text {
			return true
		}
	}
	return false
}

func jsonEqual(t *testing.T, got interface{}, want string) {
	t.Helper()
	var w interface{}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		t.Fatalf("got %v, want %s", got, want)
	}
}

func TestDriverAppendIdleAndMetadata(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	sp := newStepper(textReply("ok"))
	p, s := submissionDriver(t, nil, sp)
	p.hello()

	add := fmt.Sprintf(`{"kind":"job_report","data":{"job":7},"text":"job 7 done","images":[{"name":"a.png","data":%q}],"key":"j7"}`, pngData(t))
	entry, _ := p.success(p.request("append_entry", add))["entry_id"].(string)
	if entry == "" {
		t.Fatal("no entry_id")
	}
	// The strict reply order shows no operation frames in between.
	if st := p.success(p.request("state", `{}`)); st["running"] != false || st["interrupted"] != false {
		t.Fatalf("state = %v", st)
	}
	if dup := p.success(p.request("append_entry", add)); dup["duplicate"] != true || dup["entry_id"] != entry {
		t.Fatalf("duplicate = %v", dup)
	}
	p.success(p.request("append_entry", `{"kind":"call_event","data":[1,{"a":null}]}`))
	p.code(p.request("append_entry", `{"data":{}}`), "invalid_params")

	f := &frames{p: p}
	id := p.request("prompt", `{"text":"hi","key":"p","metadata":{"from":"slack","files":["a"]}}`)
	f.result(id)
	jsonEqual(t, f.event("committed")["metadata"], `{"from":"slack","files":["a"]}`)
	<-sp.started
	sp.release <- struct{}{}
	f.typ("operation_finished")

	req := sp.requests()
	if len(req) != 1 {
		t.Fatalf("requests = %d", len(req))
	}
	var appended *core.Message
	for i := range req[0] {
		if req[0][i].Text() == "job 7 done" {
			appended = &req[0][i]
		}
	}
	if appended == nil || len(appended.Blocks) != 2 || appended.Blocks[1].Type != core.BlockImage || !hasUserText(req[0], "hi") {
		t.Fatalf("model request = %+v", req[0])
	}
	p.shutdown()

	// Kind, data, and metadata survive a resume.
	log, err := session.Open(s.Log.Path())
	if err != nil {
		t.Fatal(err)
	}
	p, _ = submissionDriver(t, log, newStepper())
	p.hello()
	entries := p.success(p.request("history_page", `{}`))["entries"].([]interface{})
	var kinds []string
	for _, e := range entries {
		e := e.(map[string]interface{})
		kinds = append(kinds, e["kind"].(string))
		switch e["client_kind"] {
		case "job_report":
			jsonEqual(t, e["data"], `{"job":7}`)
			if m := e["message"].(map[string]interface{}); len(m["blocks"].([]interface{})) != 2 {
				t.Fatalf("job entry = %v", e)
			}
		case "call_event":
			jsonEqual(t, e["data"], `[1,{"a":null}]`)
			if e["message"] != nil {
				t.Fatalf("data-only entry = %v", e)
			}
		}
		if e["kind"] == "message" && e["message"].(map[string]interface{})["role"] == "user" {
			jsonEqual(t, e["metadata"], `{"from":"slack","files":["a"]}`)
		}
	}
	if !reflect.DeepEqual(kinds, []string{"client", "client", "message", "message"}) {
		t.Fatalf("history kinds = %v", kinds)
	}
	if dup := p.success(p.request("append_entry", add)); dup["entry_id"] != entry {
		t.Fatalf("duplicate after resume = %v", dup)
	}
	p.shutdown()
}

func TestDriverAppendDuringRun(t *testing.T) {
	call := core.Block{Type: core.BlockToolCall, CallID: "c1", Name: "t", Args: json.RawMessage(`{}`)}
	sp := newStepper(core.Message{Role: core.RoleAssistant, Blocks: []core.Block{call}}, textReply("done"))
	runs := 0
	p, s := submissionDriver(t, nil, sp, countTool{&runs})
	p.hello()
	f := &frames{p: p}

	op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
	f.event("committed")
	<-sp.started
	// Admitted while the first request is in flight; delivered after the tool result.
	add := f.result(p.request("append_entry", `{"kind":"bot","data":{"n":1},"text":"from bot","key":"b"}`))
	if add["operation_id"] != op {
		t.Fatalf("append reply = %v", add)
	}
	steer := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"more","metadata":{"m":1}}`, op))
	f.result(steer)
	sp.release <- struct{}{}
	d := f.event("delivered")
	if d["client_kind"] != "bot" || d["entry_id"] == nil {
		t.Fatalf("delivered = %v", d)
	}
	jsonEqual(t, d["data"], `{"n":1}`)
	if d = f.event("delivered"); d["request_id"] != float64(steer) {
		t.Fatalf("delivered steer = %v", d)
	}
	jsonEqual(t, d["metadata"], `{"m":1}`)
	<-sp.started
	if msgs := sp.requests()[1]; !hasUserText(msgs, "from bot") || msgs[len(msgs)-1].Text() != "more" {
		t.Fatalf("second request = %+v", msgs)
	}

	// Appended during the final request: committed at settlement, with no further request.
	late := p.request("append_entry", `{"kind":"bot","text":"late","key":"l"}`)
	f.result(late)
	sp.release <- struct{}{}
	d = f.event("delivered")
	lateID := d["entry_id"]
	if d["request_id"] != float64(late) || lateID == nil {
		t.Fatalf("delivered late = %v", d)
	}
	if fin := f.typ("operation_finished"); fin["outcome"] != "completed" || len(fin["undelivered_request_ids"].([]interface{})) != 0 {
		t.Fatalf("finished = %v", fin)
	}
	if n := len(sp.requests()); n != 2 || runs != 1 {
		t.Fatalf("requests %d, tool runs %d", n, runs)
	}
	if dup := f.result(p.request("append_entry", `{"kind":"bot","text":"late","key":"l"}`)); dup["entry_id"] != lateID {
		t.Fatalf("duplicate = %v", dup)
	}
	p.shutdown()

	l, err := session.Open(s.Log.Path())
	if err != nil {
		t.Fatal(err)
	}
	if l.Interrupted() {
		t.Fatal("trailing client entry reported as interrupted")
	}
	got := userTexts(t, s.Log.Path())
	if !reflect.DeepEqual(got, []string{"hi", "from bot", "more", "late"}) {
		t.Fatalf("user messages = %q", got)
	}
}

func TestDriverAppendAbortReleasesKey(t *testing.T) {
	sp := newStepper(textReply("never"))
	p, s := submissionDriver(t, nil, sp)
	p.hello()
	f := &frames{p: p}
	op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
	f.event("committed")
	<-sp.started
	add := p.request("append_entry", `{"kind":"bot","data":null,"text":"queued entry","key":"x"}`)
	f.result(add)
	f.result(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
	fin := f.typ("operation_finished")
	if ids, _ := fin["undelivered_request_ids"].([]interface{}); fin["outcome"] != "aborted" || len(ids) != 1 || ids[0] != float64(add) {
		t.Fatalf("finished = %v", fin)
	}
	// The key is free: the retry saves the entry instead of reporting a duplicate.
	retry := f.result(p.request("append_entry", `{"kind":"bot","data":null,"text":"queued entry","key":"x"}`))
	if retry["duplicate"] != nil || retry["entry_id"] == nil {
		t.Fatalf("retry = %v", retry)
	}
	entries := f.result(p.request("history_page", `{}`))["entries"].([]interface{})
	last := entries[len(entries)-1].(map[string]interface{})
	if data, ok := last["data"]; !ok || data != nil || last["client_kind"] != "bot" {
		t.Fatalf("explicit null data = %v", last)
	}
	p.shutdown()
	n := 0
	for _, text := range userTexts(t, s.Log.Path()) {
		if text == "queued entry" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("saved %d copies", n)
	}
}

// Inputs that arrive after the agent's run returned but before the operation
// settles are recovered in arrival order, with one run for the steering.
func TestDriverAppendAtSettlement(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, tc := range []struct {
		name  string
		order []string
		want  []string
	}{
		{"steer first", []string{"steer", "append"}, []string{"hi", "more", "entry"}},
		{"append first", []string{"append", "steer"}, []string{"hi", "entry", "more"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := newStepper(textReply("one"), textReply("two"))
			p, s := submissionDriver(t, nil, sp)
			p.hello()
			ranOut, hold := make(chan struct{}), make(chan struct{})
			run, first := s.run, true
			s.run = func(ctx context.Context, q core.QueuedMessage) error {
				err := run(ctx, q)
				if first { // the prompt; promoted input runs straight through
					first = false
					close(ranOut)
					<-hold
				}
				return err
			}
			f := &frames{p: p}
			op := f.result(p.request("prompt", `{"text":"hi"}`))["operation_id"].(string)
			<-sp.started
			sp.release <- struct{}{}
			<-ranOut
			ids := map[string]int64{}
			for _, kind := range tc.order {
				if kind == "steer" {
					ids[kind] = p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"more","metadata":null}`, op))
				} else {
					ids[kind] = p.request("append_entry", `{"kind":"bot","text":"entry"}`)
				}
				f.result(ids[kind])
			}
			close(hold)
			for _, kind := range tc.order {
				if d := f.event("delivered"); d["request_id"] != float64(ids[kind]) {
					t.Fatalf("delivered %v, want %s first", d, kind)
				} else if _, ok := d["metadata"]; kind == "steer" && !ok {
					t.Fatalf("steer lost explicit null metadata: %v", d)
				}
			}
			<-sp.started
			sp.release <- struct{}{}
			if fin := f.typ("operation_finished"); fin["outcome"] != "completed" {
				t.Fatalf("finished = %v", fin)
			}
			if n := len(sp.requests()); n != 2 {
				t.Fatalf("requests = %d", n)
			}
			p.shutdown()
			if got := userTexts(t, s.Log.Path()); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("user messages = %q", got)
			}
		})
	}
}

func TestDriverAppendBusyDuringCompactAndCheck(t *testing.T) {
	p, s := submissionDriver(t, nil, newStepper())
	compacted, checked := make(chan struct{}), make(chan struct{})
	s.compact = func(_ context.Context, _ string) error { <-compacted; return nil }
	s.check = func(_ context.Context) error { <-checked; return nil }
	gate := true
	s.next = func(bool, ...string) app.Action {
		if gate {
			gate = false
			return app.ActGate
		}
		return app.ActDone
	}
	p.hello()
	f := &frames{p: p}
	f.result(p.request("compact", `{}`))
	if st := f.typ("operation_started"); st["kind"] != "compact" {
		t.Fatalf("started = %v", st)
	}
	f.code(p.request("append_entry", `{"kind":"bot","text":"x","key":"z"}`), "busy")
	close(compacted)
	f.typ("operation_finished")
	if st := f.typ("operation_started"); st["kind"] != "check" {
		t.Fatalf("started = %v", st)
	}
	f.code(p.request("append_entry", `{"kind":"bot","text":"x","key":"z"}`), "busy")
	close(checked)
	f.typ("operation_finished")
	// The refused key is free.
	if r := f.result(p.request("append_entry", `{"kind":"bot","text":"x","key":"z"}`)); r["entry_id"] == nil {
		t.Fatalf("append = %v", r)
	}
	p.shutdown()
}

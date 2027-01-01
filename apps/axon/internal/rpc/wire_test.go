package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestWireReadSequence(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader("{\"id\":1,\"method\":\"hello\",\"params\":{\"version\":1}}\r\n"+
		"{\"id\":3,\"method\":\"prompt\",\"params\":{\"text\":\"你好\"}}\n"), 16)
	for _, want := range []request{
		{1, "hello", json.RawMessage(`{"version":1}`)},
		{3, "prompt", json.RawMessage(`{"text":"你好"}`)},
	} {
		got, pErr, err := readRequest(r, want.ID-1)
		if pErr != nil || err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("readRequest = %+v, %+v, %v; want %+v", got, pErr, err, want)
		}
	}
	if _, pErr, err := readRequest(r, 3); pErr != nil || err != io.EOF {
		t.Fatalf("at a frame boundary: %+v, %v; want EOF", pErr, err)
	}
}

func TestWireReadRequestErrors(t *testing.T) {
	for _, tt := range []struct {
		name, line, code string
		id               int64
	}{
		{"empty", "\n", "invalid_frame", 0},
		{"incomplete", `{"id":5,"method":"state","params":{}}`, "invalid_frame", 0},
		{"broken JSON", "{\"id\":5,\n", "invalid_frame", 0},
		{"bad UTF-8", "{\"id\":5,\"method\":\"\xff\",\"params\":{}}\n", "invalid_frame", 0},
		{"batch", "[{}]\n", "invalid_frame", 0},
		{"null", "null\n", "invalid_frame", 0},
		{"two objects", "{\"id\":5} {}\n", "invalid_frame", 0},
		{"duplicate id", `{"id":5,"\u0069d":5,"method":"state","params":{}}` + "\n", "invalid_frame", 0},
		{"duplicate method", `{"method":"state","method":"models","id":5,"params":{}}` + "\n", "invalid_frame", 5},
		{"duplicate nested", `{"params":{"images":[{"name":"a","\u006eame":"b"}]},"id":5,"method":"prompt"}` + "\n", "invalid_frame", 5},
		{"duplicate nested but stale id", `{"id":4,"method":"prompt","params":{"text":"a","text":"b"}}` + "\n", "invalid_frame", 0},
		{"duplicate followed by invalid JSON", `{"id":5,"method":"state","method":"models","params":` + "\n", "invalid_frame", 0},
		{"missing id", `{"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id wrong case", `{"ID":5,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id reused", `{"id":4,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id decreasing", `{"id":3,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id zero", `{"id":0,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id negative", `{"id":-5,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id fraction", `{"id":5.0,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id exponent", `{"id":5e0,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id string", `{"id":"5","method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"id too big", `{"id":9007199254740992,"method":"state","params":{}}` + "\n", "invalid_request", 0},
		{"method wrong type", `{"id":5,"method":8,"params":{}}` + "\n", "invalid_request", 5},
		{"method null", `{"id":5,"method":null,"params":{}}` + "\n", "invalid_request", 5},
		{"method missing", `{"id":5,"params":{}}` + "\n", "invalid_request", 5},
		{"method empty", `{"id":5,"method":"","params":{}}` + "\n", "invalid_request", 5},
		{"missing params", `{"id":5,"method":"state"}` + "\n", "invalid_request", 5},
		{"params wrong case", `{"id":5,"method":"state","Params":{}}` + "\n", "invalid_request", 5},
		{"extra key", `{"id":5,"method":"state","params":{},"other":null}` + "\n", "invalid_request", 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, pErr, err := readRequest(bufio.NewReader(strings.NewReader(tt.line)), 4)
			if err != nil || pErr == nil || pErr.Code != tt.code || pErr.Fatal != (tt.code == "invalid_frame") || got.ID != tt.id {
				t.Fatalf("readRequest = %+v, %+v, %v; want ID %d and %s", got, pErr, err, tt.id, tt.code)
			}
		})
	}
}

func TestWireReadRequestMaxID(t *testing.T) {
	r := bufio.NewReader(strings.NewReader(`{"id":9007199254740991,"method":"future_method","params":null}` + "\n"))
	got, pErr, err := readRequest(r, 0)
	if pErr != nil || err != nil || got.ID != 9007199254740991 || got.Method != "future_method" || string(got.Params) != "null" {
		t.Fatalf("readRequest = %+v, %+v, %v; want envelope with raw parameters", got, pErr, err)
	}
}

type wireReadFailure struct{ err error }

func (r wireReadFailure) Read([]byte) (int, error) { return 0, r.err }

func TestWireReadRequestIOError(t *testing.T) {
	want := errors.New("stream failed")
	r := bufio.NewReader(io.MultiReader(strings.NewReader(`{"id":5,`), wireReadFailure{want}))
	if _, pErr, err := readRequest(r, 4); pErr != nil || err != want {
		t.Fatalf("readRequest = %+v, %v; want I/O error", pErr, err)
	}
}

type wireSpaces struct{}

func (wireSpaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestWireReadRequestSize(t *testing.T) {
	const frame = `{"id":1,"method":"state","params":{}}`
	for _, tt := range []struct {
		name, tail string
		wantFatal  bool
	}{
		{"exactly 64 MiB", "\n", false},
		{"over 64 MiB including CR", "\r\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := bufio.NewReader(io.MultiReader(strings.NewReader(frame), io.LimitReader(wireSpaces{}, (64<<20)-int64(len(frame))), strings.NewReader(tt.tail)))
			got, pErr, err := readRequest(r, 0)
			if err != nil || tt.wantFatal && (pErr == nil || pErr.Code != "invalid_frame" || !pErr.Fatal || got.ID != 0) ||
				!tt.wantFatal && (pErr != nil || got.ID != 1) {
				t.Fatalf("readRequest = %+v, %+v, %v; want fatal %v", got, pErr, err, tt.wantFatal)
			}
		})
	}
}

func TestWireParams(t *testing.T) {
	type image struct {
		Name string `json:"name"`
		Data string `json:"data"`
	}
	type input struct {
		ReadOnly bool    `json:"read_only"`
		Text     *string `json:"text,omitempty"`
		Images   []image `json:"images,omitempty"`
		Selected []int   `json:"selected,omitempty"`
	}
	text := ""
	for _, tt := range []struct {
		raw  string
		want *input
	}{
		{`{"read_only":false}`, &input{}},
		{`{"read_only":true,"text":"","images":[{"name":"x","data":"AAAA"}],"selected":[0,3]}`, &input{true, &text, []image{{"x", "AAAA"}}, []int{0, 3}}},
		{`{"read_only":true,"images":[]}`, &input{ReadOnly: true, Images: []image{}}},
		{`{}`, nil},
		{`null`, nil},
		{`[]`, nil},
		{`{"READ_ONLY":true}`, nil},
		{`{"read_only":"true"}`, nil},
		{`{"read_only":null}`, nil},
		{`{"read_only":false,"text":null}`, nil},
		{`{"read_only":false,"text":1}`, nil},
		{`{"read_only":false,"images":null}`, nil},
		{`{"read_only":false,"images":[null]}`, nil},
		{`{"read_only":false,"images":[{"name":"x"}]}`, nil},
		{`{"read_only":false,"images":[{"Name":"x","data":"AAAA"}]}`, nil},
		{`{"read_only":false,"images":[{"name":"x","data":"AAAA","path":"x"}]}`, nil},
		{`{"read_only":false,"images":[{"name":"x","data":null}]}`, nil},
		{`{"read_only":false,"images":[{"name":"x","data":"AAAA","name":"y"}]}`, nil},
		{`{"read_only":false,"selected":[null]}`, nil},
		{`{"read_only":false,"selected":[1.0]}`, nil},
		{`{"read_only":false,"selected":[1e0]}`, nil},
		{`{"read_only":false,"selected":["0"]}`, nil},
		{`{"read_only":false,"other":0}`, nil},
		{`{"read_only":false} {}`, nil},
		{`{"read_only":false,"selected":[`, nil},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			initial := input{ReadOnly: true}
			got := initial
			pErr := params(json.RawMessage(tt.raw), &got)
			if tt.want == nil {
				if pErr == nil || pErr.Code != "invalid_params" || pErr.Fatal || !reflect.DeepEqual(got, initial) {
					t.Fatalf("params error = %+v, destination = %+v; want invalid_params without changing destination", pErr, got)
				}
			} else if pErr != nil || !reflect.DeepEqual(got, *tt.want) {
				t.Fatalf("params error = %+v, destination = %+v; want %+v", pErr, got, *tt.want)
			}
		})
	}
	var none struct{}
	if pErr := params(json.RawMessage(`{}`), &none); pErr != nil {
		t.Fatalf("empty params: %+v", pErr)
	}
	if pErr := params(json.RawMessage(`{"unused":1}`), &none); pErr == nil || pErr.Code != "invalid_params" {
		t.Fatalf("extra parameter: %+v", pErr)
	}
}

func TestWireResponse(t *testing.T) {
	assertWireJSON(t, replyResult(1, nil), `{"id":1,"result":{}}`)
	assertWireJSON(t, replyResult(2, false), `{"id":2,"result":false}`)
	assertWireJSON(t, replyError(3, &protocolError{Code: "unsupported_version", Message: "Use version 1.", SupportedVersions: []int{1}, Fatal: true}),
		`{"id":3,"error":{"code":"unsupported_version","message":"Use version 1.","supported_versions":[1]}}`)
	assertWireJSON(t, replyError(0, &protocolError{Code: "invalid_frame", Message: "Bad frame.", Fatal: true}),
		`{"id":null,"error":{"code":"invalid_frame","message":"Bad frame."}}`)
}

func TestWireCoreEvents(t *testing.T) {
	call := core.Block{Type: core.BlockToolCall, CallID: "call1", Name: "read", Args: json.RawMessage(`{"path":"README.md"}`)}
	result := core.Message{Role: core.RoleTool, CallID: "call1", ToolName: "read"}
	for _, tt := range []struct {
		name, operationID, subagentID string
		event                         core.Event
		requestID                     int64
		followUp                      bool
		want                          string
	}{
		{name: "run_start", operationID: "op1", event: core.Event{Kind: core.EvRunStart}, want: `{"type":"event","kind":"run_start","source":"root","operation_id":"op1","data":{}}`},
		{name: "delta", operationID: "op1", event: core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaToolCall, Text: "read"}}, want: `{"type":"event","kind":"delta","source":"root","operation_id":"op1","data":{"kind":"tool_call","text":"read"}}`},
		{name: "assistant", operationID: "op1", event: core.Event{Kind: core.EvAssistant, Message: &core.Message{
			Role: core.RoleAssistant, Provider: "demo", API: "demo-api", Model: "m1", Thinking: "medium", StopReason: core.StopEnd,
			Usage: &core.Usage{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, Reasoning: 5, Cost: 0.06},
			Blocks: []core.Block{
				{Type: core.BlockThinking, Text: "consider", Opaque: json.RawMessage(`{"token":"secret"}`)},
				{Type: core.BlockText, Text: ""},
				{Type: core.BlockImage, MIME: "image/png", Blob: "abc.png"},
				{Type: core.BlockToolCall, CallID: "t1", Name: "tool"},
			},
		}}, want: `{"type":"event","kind":"assistant","source":"root","operation_id":"op1","data":{"message":{"role":"assistant","blocks":[{"type":"thinking","text":"consider"},{"type":"text","text":""},{"type":"image","mime":"image/png","blob":"abc.png"},{"type":"tool_call","call_id":"t1","name":"tool","args":null}],"provider":"demo","api":"demo-api","model":"m1","thinking":"medium","usage":{"input":1,"output":2,"cache_read":3,"cache_write":4,"reasoning":5,"cost":0.06},"stop_reason":"stop"}}}`},
		{name: "tool_start", operationID: "op1", subagentID: "child1", event: core.Event{Kind: core.EvToolStart, Call: &call, Parent: "parent"}, want: `{"type":"event","kind":"tool_start","source":"subagent","subagent_id":"child1","operation_id":null,"data":{"call":{"type":"tool_call","call_id":"call1","name":"read","args":{"path":"README.md"}},"parent_call_id":"parent"}}`},
		{name: "tool_end", operationID: "op1", event: core.Event{Kind: core.EvToolEnd, Call: &call, Parent: "parent", Message: &result, Elapsed: 5900 * time.Microsecond, Read: true}, want: `{"type":"event","kind":"tool_end","source":"root","operation_id":"op1","data":{"call":{"type":"tool_call","call_id":"call1","name":"read","args":{"path":"README.md"}},"parent_call_id":"parent","message":{"role":"tool","call_id":"call1","tool_name":"read","is_error":false,"blocks":[]},"elapsed_ms":5,"read":true}}`},
		{name: "tool_end no result", operationID: "op1", event: core.Event{Kind: core.EvToolEnd, Call: &call}, want: `{"type":"event","kind":"tool_end","source":"root","operation_id":"op1","data":{"call":{"type":"tool_call","call_id":"call1","name":"read","args":{"path":"README.md"}},"parent_call_id":"","message":null,"elapsed_ms":0,"read":false}}`},
		{name: "retry", operationID: "op1", event: core.Event{Kind: core.EvRetry, Text: "retrying", Delay: 2*time.Second + time.Microsecond}, want: `{"type":"event","kind":"retry","source":"root","operation_id":"op1","data":{"text":"retrying","delay_ms":2000}}`},
		{name: "startup notice", event: core.Event{Kind: core.EvNotice, Text: "started"}, want: `{"type":"event","kind":"notice","source":"root","operation_id":null,"data":{"text":"started"}}`},
		{name: "run_end", operationID: "op1", event: core.Event{Kind: core.EvRunEnd}, want: `{"type":"event","kind":"run_end","source":"root","operation_id":"op1","data":{"error":null}}`},
		{name: "run_end cancelled", operationID: "op1", event: core.Event{Kind: core.EvRunEnd, Err: fmt.Errorf("wrapping: %w", context.Canceled)}, want: `{"type":"event","kind":"run_end","source":"root","operation_id":"op1","data":{"error":{"code":"cancelled","message":"Operation aborted."}}}`},
		{name: "run_end failed", operationID: "op1", event: core.Event{Kind: core.EvRunEnd, Err: errors.New("provider failed")}, want: `{"type":"event","kind":"run_end","source":"root","operation_id":"op1","data":{"error":{"code":"operation_failed","message":"provider failed"}}}`},
		{name: "run_record", operationID: "op1", event: core.Event{Kind: core.EvRunRecord, Record: &core.RunRecord{Check: core.RecordCheck{Command: "make", Result: "passed"}, Advisory: "none"}}, want: `{"type":"event","kind":"run_record","source":"root","operation_id":"op1","data":{"record":{"check":{"command":"make","result":"passed","failedAttempts":0},"tree":"","changed":null,"openSteps":null,"advisory":"none","incomplete":false,"stepsOmitted":0,"steps":null}}}`},
		{name: "check_start", operationID: "op1", event: core.Event{Kind: core.EvCheckStart, Check: &core.CheckResult{Command: "make check", File: "AGENTS.md"}}, want: `{"type":"event","kind":"check_start","source":"root","operation_id":"op1","data":{"command":"make check","file":"AGENTS.md"}}`},
		{name: "check_end", operationID: "op1", event: core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{Command: "make check", File: "AGENTS.md", ExitCode: 2, TimedOut: true, Cancelled: true, Elapsed: 1199 * time.Microsecond}}, want: `{"type":"event","kind":"check_end","source":"root","operation_id":"op1","data":{"command":"make check","file":"AGENTS.md","exit_code":2,"passed":false,"timed_out":true,"cancelled":true,"elapsed_ms":1,"open_steps":[]}}`},
		{name: "check_end plan", operationID: "op1", event: core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{OpenSteps: []string{"one", "two"}}}, want: `{"type":"event","kind":"check_end","source":"root","operation_id":"op1","data":{"command":"","file":"","exit_code":0,"passed":false,"timed_out":false,"cancelled":false,"elapsed_ms":0,"open_steps":["one","two"]}}`},
		{name: "delivered", operationID: "op1", requestID: 7, followUp: true, event: core.Event{Kind: core.EvDelivered, Queued: &core.QueuedMessage{
			Text: "expanded", Display: "original", Images: []core.Block{{Type: core.BlockImage, MIME: "image/gif", Blob: "abc.gif"}},
			DisplayImages: []core.Image{{Name: "a.gif", MIME: "image/gif", Width: 2, Height: 3, Data: []byte("binary"), Ext: ".gif"}},
		}, EntryID: "e1"}, want: `{"type":"event","kind":"delivered","source":"root","operation_id":"op1","data":{"request_id":7,"text":"expanded","display_text":"original","images":[{"type":"image","mime":"image/gif","blob":"abc.gif"}],"display_images":[{"name":"a.gif","mime":"image/gif","width":2,"height":3}],"follow_up":true,"entry_id":"e1"}}`},
		{name: "committed", operationID: "op1", requestID: 3, event: core.Event{Kind: evCommitted, EntryID: "e0"}, want: `{"type":"event","kind":"committed","source":"root","operation_id":"op1","data":{"request_id":3,"entry_id":"e0"}}`},
		{name: "delivered without request", operationID: "op1", event: core.Event{Kind: core.EvDelivered, Queued: &core.QueuedMessage{Text: "internal"}}, want: `{"type":"event","kind":"delivered","source":"root","operation_id":"op1","data":{"request_id":null,"text":"internal","display_text":"","images":[],"display_images":[],"follow_up":false,"entry_id":null}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertWireJSON(t, eventFrame(tt.event, tt.operationID, tt.subagentID, tt.requestID, tt.followUp), tt.want)
		})
	}
}

func TestWireEventSnapshot(t *testing.T) {
	args := json.RawMessage(`{"k":1}`)
	blocks := []core.Block{{Type: core.BlockToolCall, Args: args}}
	u := core.Usage{Input: 12}
	m := &core.Message{Role: core.RoleAssistant, Blocks: blocks, Usage: &u}
	assistant := eventFrame(core.Event{Kind: core.EvAssistant, Message: m}, "op1", "", 0, false)
	steps := []string{"original"}
	check := eventFrame(core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{OpenSteps: steps}}, "op1", "", 0, false)
	q := &core.QueuedMessage{Images: blocks, DisplayImages: []core.Image{{Name: "original"}}}
	delivered := eventFrame(core.Event{Kind: core.EvDelivered, Queued: q}, "op1", "", 0, false)
	args[5], blocks[0].Type, m.Role, u.Input = '2', core.BlockText, core.RoleUser, 99
	steps[0], q.DisplayImages[0].Name = "changed", "changed"
	assertWireJSON(t, assistant, `{"type":"event","kind":"assistant","source":"root","operation_id":"op1","data":{"message":{"role":"assistant","blocks":[{"type":"tool_call","call_id":"","name":"","args":{"k":1}}],"usage":{"input":12,"output":0,"cache_read":0,"cache_write":0,"reasoning":0,"cost":0}}}}`)
	assertWireJSON(t, check, `{"type":"event","kind":"check_end","source":"root","operation_id":"op1","data":{"command":"","file":"","exit_code":0,"passed":false,"timed_out":false,"cancelled":false,"elapsed_ms":0,"open_steps":["original"]}}`)
	assertWireJSON(t, delivered, `{"type":"event","kind":"delivered","source":"root","operation_id":"op1","data":{"request_id":null,"text":"","display_text":"","images":[{"type":"tool_call","call_id":"","name":"","args":{"k":1}}],"display_images":[{"name":"original","mime":"","width":0,"height":0}],"follow_up":false,"entry_id":null}}`)
}

func assertWireJSON(t *testing.T, value interface{}, want string) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var gotFields, wantFields interface{}
	if err := json.Unmarshal(data, &gotFields); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantFields); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotFields, wantFields) {
		t.Errorf("got  %s\nwant %s", data, want)
	}
}

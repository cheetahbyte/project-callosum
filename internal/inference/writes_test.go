package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

const contentSentinel = "secret-file-content-5be1"

// mutationOK answers write and edit like a workspace handler would.
func mutationOK(_ context.Context, name string, args json.RawMessage) (string, error) {
	if name != "write" && name != "edit" {
		return resultSentinel, nil
	}
	var a struct{ Path string }
	_ = json.Unmarshal(args, &a)
	b, _ := json.Marshal(map[string]string{"path": strings.TrimPrefix(a.Path, "./"), "revision": "rev-2"})
	return string(b), nil
}

func finishedTools(rec *recorder) []ToolInfo {
	var out []ToolInfo
	for _, ti := range toolEvents(rec) {
		if ti.Phase == ToolFinished {
			out = append(out, ti)
		}
	}
	return out
}

func TestRunWithWritesOffersAndDispatchesWriteAndEdit(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "read", `{"path":"notes/a.txt"}`),
			callBlock("call-2", "write", `{"content":"`+contentSentinel+`","path":"./notes/a.txt"}`),
			callBlock("call-3", "edit", `{"path":"notes/a.txt","old":"`+contentSentinel+`","new":"`+argSentinel+`","revision":"rev-1"}`),
			callBlock("call-4", "write", `{"path":"b.txt","content":"","revision":"rev-9"}`)),
		reply("Edited.", soma.StopEnd, nil),
	))
	h := &handler{fn: mutationOK}
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)

	res, err := RunWithWrites(ctx, f.config(), "edit it", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 4 {
		t.Fatalf("result = %+v", res)
	}
	want := []invocation{
		{"read", `{"path":"notes/a.txt"}`},
		{"write", `{"path":"./notes/a.txt","content":"` + contentSentinel + `"}`},
		{"edit", `{"path":"notes/a.txt","old":"` + contentSentinel + `","new":"` + argSentinel + `","revision":"rev-1"}`},
		{"write", `{"path":"b.txt","content":"","revision":"rev-9"}`},
	}
	if got := h.invocations(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("invocations = %v\nwant %v", got, want)
	}

	for i, b := range f.bodies {
		var names []string
		for _, ts := range b.Request.Tools {
			names = append(names, ts.Name)
			var schema struct {
				Required   []string                   `json:"required"`
				Properties map[string]json.RawMessage `json:"properties"`
				Additional *bool                      `json:"additionalProperties"`
			}
			if err := json.Unmarshal(ts.Schema, &schema); err != nil || schema.Additional == nil || *schema.Additional {
				t.Fatalf("request %d: %s schema is not strict: %s", i, ts.Name, ts.Schema)
			}
			wantReq := map[string]string{"list": "[path]", "read": "[path]", "write": "[path content]", "edit": "[path old new revision]", "find": "[pattern]", "grep": "[pattern]"}[ts.Name]
			if fmt.Sprint(schema.Required) != wantReq {
				t.Fatalf("request %d: %s required = %v", i, ts.Name, schema.Required)
			}
			if ts.Name == "write" && schema.Properties["revision"] == nil {
				t.Fatalf("write schema lacks optional revision: %s", ts.Schema)
			}
		}
		if fmt.Sprint(names) != "[list read find grep write edit]" {
			t.Fatalf("request %d tools = %v", i, names)
		}
	}

	var got []string
	for _, ti := range toolEvents(rec) {
		got = append(got, ti.Name+":"+string(ti.Phase)+":"+string(ti.Outcome)+":"+ti.ChangedPath)
	}
	wantEvents := "[read:started:: read:finished:ok: write:started:: write:finished:ok:notes/a.txt edit:started:: edit:finished:ok:notes/a.txt write:started:: write:finished:ok:b.txt]"
	if fmt.Sprint(got) != wantEvents {
		t.Fatalf("tool events = %v", got)
	}

	msgs := f.bodies[1].Request.Messages[2:]
	if m := msgs[1]; m.IsError || m.Text() != `{"path":"notes/a.txt","revision":"rev-2"}` {
		t.Fatalf("write result for the model = %+v", m)
	}
	assertNoLeak(t, rec, res)
	if strings.Contains(fmt.Sprintf("%+v %+v", rec.all(), res), contentSentinel) {
		t.Fatal("file content leaked into events or result")
	}
}

func TestReadOnlyRunsNeverOfferOrDispatchWrites(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("",
			callBlock("call-1", "write", `{"path":"a","content":"x"}`),
			callBlock("call-2", "edit", `{"path":"a","old":"x","new":"y","revision":"r"}`)),
		reply("Ok.", soma.StopEnd, nil),
	))
	h := &handler{fn: mutationOK}
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunWithTools(ctx, f.config(), "go", rec.observe, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v", res)
	}
	if n := len(h.invocations()); n != 0 {
		t.Fatalf("a read-only run dispatched %d mutations", n)
	}
	for _, b := range f.bodies {
		for _, ts := range b.Request.Tools {
			if ts.Name == "write" || ts.Name == "edit" || ts.Name == "shell" {
				t.Fatalf("read-only run offered %q", ts.Name)
			}
		}
	}
	for _, ti := range finishedTools(rec) {
		if ti.Name != "unknown" || ti.Outcome != ToolRejected || ti.ChangedPath != "" {
			t.Fatalf("tool event = %+v", ti)
		}
	}
	m := f.bodies[1].Request.Messages[2]
	if !m.IsError || !strings.Contains(m.Text(), "list, read, find and grep") || strings.Contains(m.Text(), "write") {
		t.Fatalf("rejection = %q", m.Text())
	}
}

func TestStreamedToolDeltasAuthorizeNothing(t *testing.T) {
	f := newFixture(t, func(s *session) {
		s.start()
		s.delta(soma.DeltaToolCall, `{"name":"write","args":{"path":"a","content":"x"}}`)
		s.done(reply("No change.", soma.StopEnd, nil), nil)
	})
	h := &handler{fn: mutationOK}
	ctx, _ := deadlineCtx(t, 5*time.Second)
	res, err := RunWithWrites(ctx, f.config(), "go", nil, h.call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 0 || len(h.invocations()) != 0 {
		t.Fatalf("result = %+v, invocations = %v", res, h.invocations())
	}
}

func TestWriteArgumentsAreStrict(t *testing.T) {
	invalid := map[string][]string{
		"write": {
			`{"path":"a"}`, `{"content":"x"}`, `{"path":"","content":"x"}`, `{"path":"a","content":null}`,
			`{"path":"a","content":1}`, `{"path":"a","content":"x","revision":""}`, `{"path":"a","content":"x","revision":null}`,
			`{"path":"a","content":"x","revision":1}`, `{"path":"a","content":"x","content":"y"}`,
			`{"path":"a","content":"x","offset":0}`, `{"path":"a","content":"x","old":"x"}`, `{"path":"a","content":"x"} {}`,
		},
		"edit": {
			`{"path":"a","old":"x","new":"y"}`, `{"path":"a","new":"y","revision":"r"}`, `{"path":"a","old":"x","revision":"r"}`,
			`{"old":"x","new":"y","revision":"r"}`, `{"path":"a","old":"","new":"y","revision":"r"}`,
			`{"path":"a","old":"x","new":"y","revision":""}`, `{"path":"a","old":"x","new":null,"revision":"r"}`,
			`{"path":"a","old":"x","new":"y","revision":"r","content":"z"}`, `{"path":"a","old":"x","old":"z","new":"y","revision":"r"}`,
		},
		"list": {`{"path":"a","content":"x"}`},
		"read": {`{"path":"a","revision":"r"}`},
	}
	for name, cases := range invalid {
		for _, args := range cases {
			if _, reason := canonicalArgs(name, json.RawMessage(args)); reason == "" {
				t.Errorf("%s args %s accepted", name, args)
			}
		}
	}
	got, reason := canonicalArgs("edit", json.RawMessage(`{"revision":"r","new":"","old":"x","path":"a"}`))
	if reason != "" || string(got) != `{"path":"a","old":"x","new":"","revision":"r"}` {
		t.Fatalf("got %s, %q", got, reason)
	}
}

func TestMutationFailuresReportNoChangedPathAndAreNotRetried(t *testing.T) {
	cases := []struct {
		name   string
		result string
		err    error
		hint   string
	}{
		{"handler error", "", errors.New("stale revision; read the file again"), "stale revision"},
		{"not JSON", "done", nil, "may have changed"},
		{"missing revision", `{"path":"a.txt"}`, nil, "may have changed"},
		{"empty revision", `{"path":"a.txt","revision":""}`, nil, "may have changed"},
		{"extra field", `{"path":"a.txt","revision":"r","content":"x"}`, nil, "may have changed"},
		{"duplicate field", `{"path":"a.txt","path":"b.txt","revision":"r"}`, nil, "may have changed"},
		{"other path", `{"path":"b.txt","revision":"r"}`, nil, "may have changed"},
		{"escaping path", `{"path":"../a.txt","revision":"r"}`, nil, "may have changed"},
		{"absolute path", `{"path":"/a.txt","revision":"r"}`, nil, "may have changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, scripted(
				toolReply("", callBlock("call-1", "write", `{"path":"a.txt","content":"x"}`)),
				reply("Stopped.", soma.StopEnd, nil),
			))
			h := &handler{fn: func(context.Context, string, json.RawMessage) (string, error) { return tc.result, tc.err }}
			rec := &recorder{}
			ctx, _ := deadlineCtx(t, 5*time.Second)
			res, err := RunWithWrites(ctx, f.config(), "go", rec.observe, h.call)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeCompleted || len(h.invocations()) != 1 {
				t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
			}
			ti := finishedTools(rec)
			if len(ti) != 1 || ti[0].Outcome != ToolError || ti[0].ChangedPath != "" {
				t.Fatalf("tool events = %+v", ti)
			}
			if m := f.bodies[1].Request.Messages[2]; !m.IsError || !strings.Contains(m.Text(), tc.hint) {
				t.Fatalf("model result = %+v", m)
			}
		})
	}
}

func TestCancellationDuringMutation(t *testing.T) {
	two := toolReply("",
		callBlock("call-1", "write", `{"path":"a.txt","content":"x"}`),
		callBlock("call-2", "write", `{"path":"b.txt","content":"x"}`))

	t.Run("completed mutation is still reported", func(t *testing.T) {
		f := newFixture(t, scripted(two))
		ctx, cancel := deadlineCtx(t, 5*time.Second)
		h := &handler{fn: func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			cancel()
			return mutationOK(ctx, name, args)
		}}
		rec := &recorder{}
		res, _ := RunWithWrites(ctx, f.config(), "go", rec.observe, h.call)
		if res.Outcome != OutcomeCancelled || len(h.invocations()) != 1 {
			t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
		}
		ti := finishedTools(rec)
		if len(ti) != 1 || ti[0].Outcome != ToolOK || ti[0].ChangedPath != "a.txt" {
			t.Fatalf("tool events = %+v", ti)
		}
		if _, posts, _ := f.counts(); posts != 1 {
			t.Fatalf("posts = %d", posts)
		}
	})
	t.Run("interrupted mutation reports no path", func(t *testing.T) {
		f := newFixture(t, scripted(two))
		ctx, cancel := deadlineCtx(t, 5*time.Second)
		h := &handler{fn: func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
			cancel()
			return "", ctx.Err()
		}}
		rec := &recorder{}
		res, _ := RunWithWrites(ctx, f.config(), "go", rec.observe, h.call)
		if res.Outcome != OutcomeCancelled || len(h.invocations()) != 1 {
			t.Fatalf("result = %+v, invocations = %d", res, len(h.invocations()))
		}
		ti := finishedTools(rec)
		if len(ti) != 1 || ti[0].Outcome != ToolCancelled || ti[0].ChangedPath != "" {
			t.Fatalf("tool events = %+v", ti)
		}
	})
}

func TestRunWithWritesRejectsInvalidInputBeforeDispatch(t *testing.T) {
	f := newFixture(t, scripted())
	ctx, _ := deadlineCtx(t, time.Second)
	if _, err := RunWithWrites(ctx, f.config(), "go", nil, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Fatalf("requests = %d", n)
	}
}

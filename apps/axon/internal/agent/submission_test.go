package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

func reserve(t *testing.T, log *session.Log, key string) *session.Submission {
	t.Helper()
	r, existing, err := log.ReserveSubmission(key)
	if err != nil || existing != "" {
		t.Fatalf("ReserveSubmission(%q) = %q, %v", key, existing, err)
	}
	return r
}

func reopenLog(t *testing.T, log *session.Log) *session.Log {
	t.Helper()
	r, err := session.Open(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestKeyedDeliveryCommits(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "in run", true: "fresh run"}[late], func(t *testing.T) {
			t.Setenv("AXON_HOME", t.TempDir())
			log := session.Create(t.TempDir(), t.TempDir(), "")
			input := core.QueuedMessage{Text: "queued", FollowUp: true, RequestID: 7, Reservation: reserve(t, log, "k")}
			var id string
			a := New(Options{Log: log, Provider: noticeProvider{}, Sink: queueSink(func(e core.Event) {
				if e.Kind == core.EvDelivered {
					id = e.EntryID
				}
			})})
			var err error
			if late {
				err = a.RunQueued(context.Background(), input)
			} else {
				a.Enqueue(input)
				err = a.Run(context.Background(), userMessage("initial"))
			}
			if err != nil || id == "" {
				t.Fatalf("run error = %v, entry ID %q", err, id)
			}
			for _, l := range []*session.Log{log, reopenLog(t, log)} {
				if r, existing, err := l.ReserveSubmission("k"); r != nil || existing != id || err != nil {
					t.Fatalf("duplicate key: %v %q %v, want existing %q", r, existing, err, id)
				}
			}
		})
	}
}

func TestKeyedRunQueuedReleasesUndelivered(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := New(Options{Log: log, Provider: noticeProvider{}})
	err := a.RunQueued(ctx, core.QueuedMessage{Text: "queued", Reservation: reserve(t, log, "k")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunQueued error = %v", err)
	}
	reserve(t, log, "k")
}

type countTool struct{ runs *int }

func (countTool) Spec() core.ToolSpec { return core.ToolSpec{Name: "t"} }
func (c countTool) Run(context.Context, core.ToolEnv, json.RawMessage) core.ToolResult {
	*c.runs++
	return core.ToolResult{Blocks: []core.Block{{Type: core.BlockText, Text: "ran"}}}
}

type recordProvider struct{ reqs *[]core.Request }

func (p recordProvider) Stream(_ context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	*p.reqs = append(*p.reqs, req)
	return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}, nil
}

func TestContinueInterrupted(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	user := func(text string) session.Entry {
		m := userMessage(text)
		return session.Entry{Kind: session.KindMessage, Message: &m}
	}
	assistant := func(b core.Block) session.Entry {
		return session.Entry{Kind: session.KindMessage, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{b}}}
	}
	call := core.Block{Type: core.BlockToolCall, CallID: "c1", Name: "t", Args: json.RawMessage(`{}`)}
	for _, tc := range []struct {
		name    string
		entries []session.Entry
		want    int // requests
	}{
		{"trailing user", []session.Entry{user("hi")}, 1},
		{"missing result", []session.Entry{user("hi"), assistant(call)}, 1},
		{"completed", []session.Entry{user("hi"), assistant(core.Block{Type: core.BlockText, Text: "bye"})}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AXON_HOME", t.TempDir())
			log := session.Create(t.TempDir(), t.TempDir(), "")
			for _, e := range tc.entries {
				if err := log.Append(e); err != nil {
					t.Fatal(err)
				}
			}
			log = reopenLog(t, log)
			if log.Interrupted() != (tc.want > 0) {
				t.Fatalf("Interrupted = %v", log.Interrupted())
			}
			var reqs []core.Request
			runs := 0
			a := New(Options{Log: log, Provider: recordProvider{&reqs}, Tools: []core.Tool{countTool{&runs}}})
			if err := a.ContinueInterrupted(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(reqs) != tc.want || runs != 0 {
				t.Fatalf("requests %d, tool runs %d", len(reqs), runs)
			}
			for _, l := range []*session.Log{log, reopenLog(t, log)} {
				users, results := 0, 0
				msgs := l.Messages()
				for _, m := range msgs {
					if m.Role == core.RoleUser {
						users++
					}
					if m.Role == core.RoleTool && m.CallID == "c1" {
						results++
					}
				}
				if l.Interrupted() || users != 1 || results > 1 || msgs[len(msgs)-1].Role != core.RoleAssistant {
					t.Fatalf("interrupted %v, users %d, results %d, messages %+v", l.Interrupted(), users, results, msgs)
				}
			}
			if tc.name == "missing result" {
				last := reqs[0].Messages[len(reqs[0].Messages)-1]
				if last.CallID != "c1" || !last.IsError || !strings.Contains(last.Text(), "unknown") {
					t.Fatalf("request ends with %+v, want unknown tool outcome", last)
				}
			}
		})
	}
}

type streamFunc func() core.Message

func (f streamFunc) Stream(context.Context, core.Request, func(core.Delta)) (core.Message, error) {
	return f(), nil
}

func TestAppendNowIdleClientOnly(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	client := func() core.QueuedMessage {
		return core.QueuedMessage{Text: "entry", Reservation: reserve(t, log, "c"), Client: &core.ClientEntry{Kind: "bot", Data: json.RawMessage(`null`)}}
	}
	var a *Agent
	var during error
	a = New(Options{Log: log, Provider: streamFunc(func() core.Message {
		_, _, during = a.AppendNow(client())
		return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}
	})})
	if err := a.Run(context.Background(), userMessage("hi")); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(during, ErrRunActive) {
		t.Fatalf("AppendNow during a run = %v", during)
	}
	if _, _, err := a.AppendNow(core.QueuedMessage{Text: "user", Reservation: reserve(t, log, "c")}); err == nil {
		t.Fatal("AppendNow accepted a user message")
	}
	// Both refusals released the key.
	id, _, err := a.AppendNow(client())
	if err != nil || id == "" {
		t.Fatalf("idle AppendNow = %q, %v", id, err)
	}
	if msgs := reopenLog(t, log).Messages(); len(msgs) != 3 || msgs[2].Text() != "entry" {
		t.Fatalf("messages = %+v", msgs)
	}
}

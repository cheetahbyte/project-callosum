package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/session"
)

func TestClientDecodesRunRecord(t *testing.T) {
	frame := []byte(`{"type":"event","kind":"run_record","source":"root","operation_id":"op1","data":{"record":{"check":{"command":"make","result":"passed","failedAttempts":0},"tree":"","changed":null,"openSteps":null,"advisory":"none","incomplete":false,"stepsOmitted":0,"steps":null}}}`)
	n, ok := decodeNotification("event", frame)
	if !ok || n.Event == nil || n.Event.Kind != core.EvRunRecord || n.Event.Record == nil || n.Event.Record.Check.Result != "passed" {
		t.Fatalf("notification %+v ok %v", n, ok)
	}
}

func TestClientRoundTrip(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var gotReply = make(chan core.Reply, 1)

	open := func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		rt := newDriverRuntime(t)
		rt.Templates = []prompt.Template{{Name: "review", Description: "Review changes"}}
		rt.Skills = []prompt.Skill{{Name: "audit"}}
		rt.run = func(rctx context.Context, m core.QueuedMessage) error {
			o.Sink.Emit(core.Event{Kind: core.EvRunStart})
			o.Sink.Emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "Hello "}})
			o.Sink.Emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: m.Text}})
			rep, err := o.User.Ask(rctx, core.Prompt{
				Header:   "Pick",
				Question: "Which one?",
				Choices:  []core.Choice{{Label: "A", Description: "first"}, {Label: "B", Description: "second"}},
			})
			if err != nil {
				return err
			}
			gotReply <- rep
			o.Sink.Emit(core.Event{Kind: core.EvAssistant, Message: &core.Message{
				Role:   core.RoleAssistant,
				Blocks: []core.Block{{Type: core.BlockText, Text: "Hello " + m.Text}},
				Usage:  &core.Usage{Input: 10, Output: 5, Cost: 0.01},
			}})
			o.Sink.Emit(core.Event{Kind: core.EvRunEnd})
			return nil
		}
		return rt, nil
	}

	srvDone := make(chan error, 1)
	go func() {
		defer func() { _ = s2cW.Close() }()
		srvDone <- serveTransport(ctx, c2sR, nopDeadlineWriter{s2cW}, func(sctx context.Context, in <-chan inputFrame, send func(interface{}) bool) error {
			return driveSession(sctx, in, send, app.Options{Cwd: t.TempDir()}, open)
		})
	}()

	cl := NewClient(s2cR, c2sW)
	defer func() { _ = cl.Close() }()

	hello, err := cl.Hello(ctx)
	if err != nil {
		t.Fatalf("Hello: %v", err)
	}
	catalog := make(map[string]SlashCommand)
	for _, c := range hello.Commands {
		catalog[c.Name] = c
	}
	if catalog["compact"].Args != "optional" || catalog["review"].Description != "Review changes" || catalog["skill:audit"].Kind != "skill" {
		t.Fatalf("unexpected command catalog: %+v", hello.Commands)
	}
	if hello.Version != 1 || hello.State.SessionID == "" {
		t.Fatalf("unexpected hello: %+v", hello)
	}

	models, err := cl.Models(ctx)
	if err != nil || len(models) == 0 {
		t.Fatalf("Models: %v (%v)", models, err)
	}

	if err := cl.SetReadOnly(ctx, true); err != nil {
		t.Fatalf("SetReadOnly: %v", err)
	}
	st, err := cl.State(ctx)
	if err != nil || !st.ReadOnly {
		t.Fatalf("State after SetReadOnly: %+v, %v", st, err)
	}

	opID, err := cl.Prompt(ctx, "world", nil)
	if err != nil || opID == "" {
		t.Fatalf("Prompt: %q, %v", opID, err)
	}

	var gotText string
	var finished *OperationFinished
	timeout := time.After(5 * time.Second)
	for finished == nil {
		select {
		case n, ok := <-cl.Notifications():
			if !ok {
				t.Fatal("notifications closed before operation_finished")
			}
			switch n.Type {
			case "event":
				if n.Event.Kind == core.EvDelta && n.Event.Delta.Kind == core.DeltaText {
					gotText += n.Event.Delta.Text
				}
			case "question":
				if err := cl.Answer(ctx, n.Question.QuestionID, core.Reply{Selected: []int{1}}); err != nil {
					t.Fatalf("Answer: %v", err)
				}
			case "operation_finished":
				finished = n.OpFinished
			}
		case <-timeout:
			t.Fatal("timed out waiting for operation_finished")
		}
	}

	if gotText != "Hello world" {
		t.Errorf("gotText = %q, want %q", gotText, "Hello world")
	}
	if finished.Outcome != "completed" {
		t.Errorf("outcome = %q, want completed", finished.Outcome)
	}
	select {
	case rep := <-gotReply:
		if len(rep.Selected) != 1 || rep.Selected[0] != 1 {
			t.Errorf("reply = %+v, want selected [1]", rep)
		}
	default:
		t.Error("expected question reply")
	}

	if err := cl.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-srvDone; err != nil {
		t.Fatalf("server exit: %v", err)
	}
}

type nopDeadlineWriter struct{ io.WriteCloser }

func (nopDeadlineWriter) SetWriteDeadline(time.Time) error { return nil }

func TestClientHistoryAndToolResult(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	open := func(_ context.Context, _ app.Options) (*sessionRuntime, error) {
		rt := newDriverRuntime(t)
		for i := range 3 {
			if err := rt.Log.Append(session.Entry{
				Kind: session.KindMessage,
				Message: &core.Message{
					Role:   core.RoleUser,
					Blocks: []core.Block{{Type: core.BlockText, Text: strings.Repeat("u", 40) + string(rune('0'+i))}},
				},
			}); err != nil {
				t.Fatal(err)
			}
			callID := "call_" + string(rune('0'+i))
			if err := rt.Log.Append(session.Entry{
				Kind: session.KindMessage,
				Message: &core.Message{
					Role: core.RoleAssistant,
					Blocks: []core.Block{
						{Type: core.BlockText, Text: "checking"},
						{Type: core.BlockToolCall, CallID: callID, Name: "read", Args: json.RawMessage(`{"path":"a.go"}`)},
					},
				},
			}); err != nil {
				t.Fatal(err)
			}
			if err := rt.Log.Append(session.Entry{
				Kind: session.KindMessage,
				Message: &core.Message{
					Role:     core.RoleTool,
					CallID:   callID,
					ToolName: "read",
					Blocks:   []core.Block{{Type: core.BlockText, Text: "file body " + callID}},
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
		return rt, nil
	}

	srvDone := make(chan error, 1)
	go func() {
		defer func() { _ = s2cW.Close() }()
		srvDone <- serveTransport(ctx, c2sR, nopDeadlineWriter{s2cW}, func(sctx context.Context, in <-chan inputFrame, send func(interface{}) bool) error {
			return driveSession(sctx, in, send, app.Options{Cwd: t.TempDir()}, open)
		})
	}()

	cl := NewClient(s2cR, c2sW)
	defer func() { _ = cl.Close() }()

	if _, err := cl.Hello(ctx); err != nil {
		t.Fatalf("Hello: %v", err)
	}

	// ToolResult found
	call, msg, err := cl.ToolResult(ctx, "call_1")
	if err != nil {
		t.Fatalf("ToolResult(call_1): %v", err)
	}
	if call.CallID != "call_1" || call.Name != "read" || msg == nil || msg.Text() != "file body call_1" {
		t.Fatalf("unexpected ToolResult: call=%+v msg=%+v", call, msg)
	}

	// ToolResult not found
	_, _, err = cl.ToolResult(ctx, "missing")
	var re *Error
	if !errors.As(err, &re) || re.Code != "not_found" {
		t.Fatalf("ToolResult(missing) = %v, want not_found", err)
	}

	// HistoryPage pagination with small max_bytes
	page1, err := cl.HistoryPage(ctx, 0, 256)
	if err != nil {
		t.Fatalf("HistoryPage(tail): %v", err)
	}
	if len(page1.Entries) == 0 || !page1.HasMore {
		t.Fatalf("page1 = %d entries, hasMore=%v; want entries and hasMore=true", len(page1.Entries), page1.HasMore)
	}
	total := len(page1.Entries)
	before := page1.Start
	for page1.HasMore {
		p, err := cl.HistoryPage(ctx, before, 256)
		if err != nil {
			t.Fatalf("HistoryPage(%d): %v", before, err)
		}
		if len(p.Entries) == 0 {
			t.Fatalf("empty page while hasMore was true")
		}
		total += len(p.Entries)
		before = p.Start
		page1.HasMore = p.HasMore
	}
	if total != 9 {
		t.Errorf("total paginated entries = %d, want 9", total)
	}

	if err := cl.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-srvDone; err != nil {
		t.Fatalf("server exit: %v", err)
	}
}

func TestClientTakeQueued(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	release := make(chan struct{})
	open := func(_ context.Context, _ app.Options) (*sessionRuntime, error) {
		rt := newDriverRuntime(t)
		rt.run = func(rctx context.Context, _ core.QueuedMessage) error {
			select {
			case <-release:
				return nil
			case <-rctx.Done():
				return rctx.Err()
			}
		}
		return rt, nil
	}

	srvDone := make(chan error, 1)
	go func() {
		defer func() { _ = s2cW.Close() }()
		srvDone <- serveTransport(ctx, c2sR, nopDeadlineWriter{s2cW}, func(sctx context.Context, in <-chan inputFrame, send func(interface{}) bool) error {
			return driveSession(sctx, in, send, app.Options{Cwd: t.TempDir()}, open)
		})
	}()

	cl := NewClient(s2cR, c2sW)
	defer func() { _ = cl.Close() }()

	if _, err := cl.Hello(ctx); err != nil {
		t.Fatalf("Hello: %v", err)
	}
	opID, err := cl.Prompt(ctx, "work", nil)
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	id1, err := cl.Steer(ctx, opID, "steer one")
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	id2, err := cl.FollowUp(ctx, opID, "follow two")
	if err != nil {
		t.Fatalf("FollowUp: %v", err)
	}
	ids, texts, err := cl.TakeQueued(ctx, opID)
	if err != nil {
		t.Fatalf("TakeQueued: %v", err)
	}
	if len(ids) != 2 || ids[0] != id1 || ids[1] != id2 {
		t.Fatalf("ids = %v, want [%d %d]", ids, id1, id2)
	}
	if len(texts) != 2 || texts[0] != "steer one" || texts[1] != "follow two" {
		t.Fatalf("texts = %v, want [steer one, follow two]", texts)
	}
	close(release)
	for n := range cl.Notifications() {
		if n.Type == "operation_finished" {
			if len(n.OpFinished.UndeliveredRequestIDs) != 0 {
				t.Errorf("undelivered = %v, want empty after TakeQueued", n.OpFinished.UndeliveredRequestIDs)
			}
			break
		}
	}
	if err := cl.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-srvDone; err != nil {
		t.Fatalf("server exit: %v", err)
	}
}

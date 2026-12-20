package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// These tests run the masking policy and context_recall against the real
// history store, in process: no command, no child process. The adapter
// below only maps fields between the two packages.

// storeRecorder records a durable run in a history turn. afterBegin, when
// set, runs once a request record committed, before the request is sent.
type storeRecorder struct {
	p          *history.Pending
	afterBegin func()
}

func (r storeRecorder) BeginRequest(ctx context.Context, s RequestStart) error {
	masks := make([]history.Mask, len(s.Masked))
	for i, m := range s.Masked {
		masks[i] = history.Mask{OperationID: m.Handle, Bytes: m.Bytes}
	}
	err := r.p.BeginRequestMasked(ctx, s.RequestID, s.Number, s.Steering, s.Notices, masks)
	if err == nil && r.afterBegin != nil {
		r.afterBegin()
	}
	return err
}

func (r storeRecorder) FinishRequest(ctx context.Context, e RequestEnd) error {
	var reply *history.ReplyRecord
	if e.Reply != nil {
		reply = &history.ReplyRecord{Text: e.Reply.Text, Aborted: e.Reply.Aborted}
		for _, c := range e.Reply.Calls {
			reply.Calls = append(reply.Calls, history.ReplyCall{Position: c.Position, CallID: c.CallID, Tool: c.Tool, Name: c.Name, Arguments: c.Arguments})
		}
	}
	return r.p.FinishRequest(ctx, e.RequestID, history.RequestResult{Outcome: string(e.Outcome), Upstream: string(e.Upstream), FinishReason: e.FinishReason, Reply: reply})
}

func (r storeRecorder) BeginOperation(ctx context.Context, o OperationIntent) error {
	return r.p.BeginOperation(ctx, history.Intent{
		ID: o.OperationID, RequestID: o.RequestID, CallID: o.CallID, Tool: o.Name, Decision: string(o.Decision), Position: o.Position, ArgsSHA256: o.ArgsSHA256,
	})
}

func (r storeRecorder) FinishOperation(ctx context.Context, e OperationEnd) error {
	return r.p.FinishOperation(ctx, e.OperationID, history.Settlement{Outcome: string(e.Outcome), Effect: "none", Result: &history.Result{Content: e.Result, IsError: e.IsError}})
}

// storedTurns converts recorded turns to the earlier turns of a run.
func storedTurns(turns []history.Turn) []Turn {
	out := make([]Turn, len(turns))
	for i, t := range turns {
		out[i] = Turn{Prompt: t.Prompt, Answer: t.Answer, Outcome: t.Outcome, Retained: t.Retained}
		for _, r := range t.Replies {
			reply := PriorReply{Text: r.Text, Aborted: r.Aborted}
			for _, c := range r.Calls {
				call := PriorCall{CallID: c.CallID, Name: c.Name, Tool: c.Tool, Arguments: c.Arguments, State: CallState(c.State), Handle: c.OperationID}
				if c.Result != nil {
					call.Result = &PriorResult{Content: c.Result.Content, IsError: c.Result.IsError, Masked: c.MaskedBy != ""}
				}
				reply.Calls = append(reply.Calls, call)
			}
			out[i].Replies = append(out[i].Replies, reply)
		}
	}
	return out
}

var storeBinding = history.Binding{Workspace: "/ws", Endpoint: "http://127.0.0.1:9/v1", Upstream: "scripted", Model: "test-model"}

// storeLimit is the context limit of the stored runs: two 5 KB results
// do not fit.
const storeLimit = 8000

// stored describes one turn run against the real store.
type stored struct {
	conv, prompt string // conv is "" for a new conversation
	call         toolHandler
	summaryOnly  bool // do not retain payloads
	// stopAfterBegin cancels the run once its nth request record
	// committed, before that request is sent; 0 never.
	stopAfterBegin int
}

// storedRun accepts o.prompt as a turn under storeLimit, runs it against f
// and finishes it as the command does.
func storedRun(t *testing.T, s *history.Store, f *fixture, o stored) (*history.Pending, Result) {
	t.Helper()
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	p, err := s.Begin(ctx, storeBinding, o.conv, o.prompt, history.Options{
		Tools: o.call != nil, Retain: !o.summaryOnly, ClientRequest: newID(),
		Check: func(prior []history.Turn, snapshot string) error {
			return CheckRunContext(storeLimit, storedTurns(prior), snapshot, "", nil, o.prompt)
		},
	})
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	rec := storeRecorder{p: p}
	begun := 0
	if o.stopAfterBegin > 0 {
		rec.afterBegin = func() {
			if begun++; begun == o.stopAfterBegin {
				cancel()
			}
		}
	}
	res, err := RunDurable(ctx, f.config(), o.prompt, nil, Durable{
		RunID: p.RunID, Prior: storedTurns(p.Prior), MaxContextBytes: storeLimit, Call: o.call, Recorder: rec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Finish(context.WithoutCancel(ctx), res.Text, string(res.Outcome)); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	return p, res
}

// fiveKB answers every read with 5000 bytes that start with the path.
func fiveKB() toolHandler {
	return func(_ context.Context, _ string, args json.RawMessage) (string, error) {
		var a struct{ Path string }
		_ = json.Unmarshal(args, &a)
		return body(a.Path+"-", 5000), nil
	}
}

func openStore(t *testing.T, dir string) *history.Store {
	t.Helper()
	s, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestMasksSurviveARestartAndRecallReadsTheStoredOriginal masks a result
// inside one run, reopens the store as a new process would, and continues:
// the mask is sent again without a new record, the stored original is
// unchanged, context_recall returns it exactly, and another conversation
// cannot reach it.
func TestMasksSurviveARestartAndRecallReadsTheStoredOriginal(t *testing.T) {
	dir := t.TempDir()
	reads := fiveKB()
	one := body("one-", 5000)

	// Run 1: two 5 KB reads under 8000 bytes; the third request masks the
	// first result.
	s := openStore(t, dir)
	f := newFixture(t, scripted(
		toolReply("", callBlock("c1", "read", `{"path":"one"}`)),
		toolReply("", callBlock("c2", "read", `{"path":"two"}`)),
		reply("both read", soma.StopEnd, nil),
	))
	first, res := storedRun(t, s, f, stored{prompt: "STANDING: read one and two", call: reads})
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("run 1 = %+v failure = %+v", res, res.Failure)
	}
	turns, err := s.Show(t.Context(), "/ws", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := turns[0].Replies[0].Calls[0], turns[0].Replies[1].Calls[0]
	if c1.MaskedBy == "" || c2.MaskedBy != "" || c1.Result.Content != one {
		t.Fatalf("after run 1: c1 masked_by=%q c2 masked_by=%q, original kept: %t", c1.MaskedBy, c2.MaskedBy, c1.Result.Content == one)
	}
	if got := toolResults(f.bodies[2].Request.Messages)["c1"]; got != wantMask(5000, c1.OperationID) {
		t.Fatalf("run 1 sent %q", got)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}

	// Run 2 after a restart, without a tool grant and within the limit.
	s = openStore(t, dir)
	recall := fmt.Sprintf(`{"handle":%q}`, c1.OperationID)
	f2 := newFixture(t, scripted(
		toolReply("", callBlock("k1", "context_recall", recall)),
		reply("recalled", soma.StopEnd, nil),
	))
	_, res = storedRun(t, s, f2, stored{conv: first.ID, prompt: "quote one again"})
	if res.Outcome != OutcomeCompleted || res.ToolCalls != 1 {
		t.Fatalf("run 2 = %+v failure = %+v", res, res.Failure)
	}
	sent := f2.bodies[0].Request.Messages
	if got := toolResults(sent); got["c1"] != wantMask(5000, c1.OperationID) || got["c2"] != body("two-", 5000) {
		t.Fatalf("run 2 did not send the recorded mask and the unmasked result: %.200v", got)
	}
	if sent[0].Text() != "STANDING: read one and two" {
		t.Fatalf("the standing prompt is %q", sent[0].Text())
	}
	size, total, next, content := page(t, toolResults(f2.bodies[1].Request.Messages)["k1"])
	if content != one || size != 5000 || total != 5000 || next != -1 {
		t.Fatalf("recall returned %d of %d bytes, next %d", size, total, next)
	}
	turns, err = s.Show(t.Context(), "/ws", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The first mask is as it was. The recalled page pushed run 2 over the
	// limit, so its second request masked the other read: a new event.
	again, two := turns[0].Replies[0].Calls[0], turns[0].Replies[1].Calls[0]
	if again.MaskedBy != c1.MaskedBy || again.Result.Content != one {
		t.Fatalf("run 2 changed the first mask: %+v", again)
	}
	if two.MaskedBy == "" || two.MaskedBy == c1.MaskedBy || two.Result.Content != body("two-", 5000) {
		t.Fatalf("the second read after run 2: masked_by=%q", two.MaskedBy)
	}
	if k1 := turns[1].Replies[0].Calls[0]; k1.Tool != "context_recall" || k1.State != history.CallConfirmed || !strings.HasSuffix(k1.Result.Content, one) {
		t.Fatalf("the recall was not recorded as an operation: %+v", k1)
	}

	// Another conversation in the same store cannot recall the handle.
	f3 := newFixture(t, scripted(
		toolReply("", callBlock("k9", "context_recall", recall)),
		reply("refused", soma.StopEnd, nil),
	))
	// It needs a mask of its own for the tool to be offered at all.
	f3first := newFixture(t, scripted(
		toolReply("", callBlock("o1", "read", `{"path":"other"}`)),
		toolReply("", callBlock("o2", "read", `{"path":"more"}`)),
		reply("read", soma.StopEnd, nil),
	))
	other, _ := storedRun(t, s, f3first, stored{prompt: "another conversation", call: reads})
	_, res = storedRun(t, s, f3, stored{conv: other.ID, prompt: "try the foreign handle"})
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("foreign run = %+v failure = %+v", res, res.Failure)
	}
	var k9 soma.Message
	for _, m := range f3.bodies[1].Request.Messages {
		if m.CallID == "k9" && m.Role == soma.RoleTool {
			k9 = m
		}
	}
	if !k9.IsError || !strings.HasPrefix(k9.Text(), `no masked tool result has handle "`+c1.OperationID+`" in this run's context`) || strings.Contains(k9.Text(), "one-") {
		t.Fatalf("a foreign handle answered %.200q", k9.Text())
	}
}

// twoReads scripts two 5 KB reads and a final answer.
func twoReads() func(*session) {
	return scripted(
		toolReply("", callBlock("c1", "read", `{"path":"one"}`)),
		toolReply("", callBlock("c2", "read", `{"path":"two"}`)),
		reply("both read", soma.StopEnd, nil),
	)
}

// TestMaskRecordedBeforeAStopIsSentByTheNextRun stops a run right after
// the request that masks a result was recorded and before it was sent, as
// a crash or an interrupt would. Nothing is lost: the next run sends the
// recorded mask, records no second one, and can recall the original.
func TestMaskRecordedBeforeAStopIsSentByTheNextRun(t *testing.T) {
	s := openStore(t, t.TempDir())
	f := newFixture(t, twoReads())
	first, res := storedRun(t, s, f, stored{prompt: "read both", call: fiveKB(), stopAfterBegin: 3})
	if res.Outcome != OutcomeCancelled || len(f.bodies) != 2 {
		t.Fatalf("run 1 = %+v after %d requests; the masking request must not be sent", res, len(f.bodies))
	}
	turns, err := s.Show(t.Context(), "/ws", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	c1 := turns[0].Replies[0].Calls[0]
	if c1.MaskedBy == "" || c1.Result.Content != body("one-", 5000) {
		t.Fatalf("the mask of the unsent request is not recorded: %+v", c1)
	}

	f2 := newFixture(t, scripted(
		toolReply("", callBlock("k1", "context_recall", fmt.Sprintf(`{"handle":%q}`, c1.OperationID))),
		reply("recalled", soma.StopEnd, nil),
	))
	_, res = storedRun(t, s, f2, stored{conv: first.ID, prompt: "go on"})
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("run 2 = %+v failure = %+v", res, res.Failure)
	}
	got := toolResults(f2.bodies[0].Request.Messages)
	if got["c1"] != wantMask(5000, c1.OperationID) || got["c2"] != body("two-", 5000) {
		t.Fatalf("run 2 sent %.200v", got)
	}
	if _, _, _, content := page(t, toolResults(f2.bodies[1].Request.Messages)["k1"]); content != body("one-", 5000) {
		t.Fatal("recall after the stop did not return the original")
	}
	turns, err = s.Show(t.Context(), "/ws", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again := turns[0].Replies[0].Calls[0].MaskedBy; again != c1.MaskedBy {
		t.Fatalf("the mask was recorded again: %q then %q", c1.MaskedBy, again)
	}
}

// TestRunWithoutRetentionRecallsInMemoryAndStoresNoPayload masks and
// recalls inside a run that does not retain context. The original lives
// only in that run: nothing of it is stored, and the next run is sent the
// usual summary, with no mask and no recall tool.
func TestRunWithoutRetentionRecallsInMemoryAndStoresNoPayload(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir)
	var handle string
	f := newFixture(t, nil)
	f.stream = func(sess *session) {
		f.mu.Lock()
		n := f.streamPosts - 1
		req := f.bodies[n].Request
		f.mu.Unlock()
		sess.start()
		switch n {
		case 0:
			sess.done(toolReply("", callBlock("c1", "read", `{"path":"one"}`)), nil)
		case 1:
			sess.done(toolReply("", callBlock("c2", "read", `{"path":"two"}`)), nil)
		case 2:
			_, rest, _ := strings.Cut(toolResults(req.Messages)["c1"], `handle "`)
			handle, _, _ = strings.Cut(rest, `"`)
			sess.done(toolReply("", callBlock("k1", "context_recall", fmt.Sprintf(`{"handle":%q}`, handle))), nil)
		default:
			sess.done(reply("done", soma.StopEnd, nil), nil)
		}
	}
	first, res := storedRun(t, s, f, stored{prompt: "read both", call: fiveKB(), summaryOnly: true})
	if res.Outcome != OutcomeCompleted || handle == "" {
		t.Fatalf("run 1 = %+v failure = %+v handle %q", res, res.Failure, handle)
	}
	if _, _, _, content := page(t, toolResults(f.bodies[3].Request.Messages)["k1"]); content != body("one-", 5000) {
		t.Fatal("recall inside the run did not return the original")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range files {
		if e.IsDir() {
			continue
		}
		b, readErr := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // The test's own temporary store.
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.Contains(string(b), "one-xxxx") {
			t.Fatalf("%s holds the payload of a run without retention", e.Name())
		}
	}

	s = openStore(t, dir)
	f2 := newFixture(t, answering("ok"))
	second, res := storedRun(t, s, f2, stored{conv: first.ID, prompt: "go on"})
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("run 2 = %+v failure = %+v", res, res.Failure)
	}
	req := f2.bodies[0].Request
	if len(req.Tools) != 0 || len(toolResults(req.Messages)) != 0 {
		t.Fatalf("a summarized turn was sent with tools %v or results", offeredTools(req))
	}
	for _, m := range req.Messages {
		if strings.Contains(m.Text(), "masked") || strings.Contains(m.Text(), handle) {
			t.Fatalf("a summarized turn mentions a mask: %q", m.Text())
		}
	}
	sizes, err := MeasureContext(storedTurns(second.Prior))
	if err != nil || sizes[0].Masked != 0 || sizes[0].Retained {
		t.Fatalf("measured %+v, %v", sizes, err)
	}
}

// TestNewestBatchMaskIsStoredAndRecalledAfterARestart reads two 5 KB files
// in one reply under 8000 bytes. The next request masks the first, unseen
// result, and the real store accepts that mask of a settled operation of
// the run. After a restart, a run without a tool grant is sent the mask,
// offered only context_recall, and reads the stored original.
func TestNewestBatchMaskIsStoredAndRecalledAfterARestart(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir)
	f := newFixture(t, scripted(
		toolReply("", callBlock("c1", "read", `{"path":"one"}`), callBlock("c2", "read", `{"path":"two"}`)),
		reply("both read", soma.StopEnd, nil),
	))
	first, res := storedRun(t, s, f, stored{prompt: "read both", call: fiveKB()})
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("run 1 = %+v failure = %+v", res, res.Failure)
	}
	turns, err := s.Show(t.Context(), "/ws", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := turns[0].Replies[0].Calls[0], turns[0].Replies[0].Calls[1]
	if c1.MaskedBy == "" || c2.MaskedBy != "" || c1.Result.Content != body("one-", 5000) {
		t.Fatalf("after run 1: c1 masked_by=%q c2 masked_by=%q", c1.MaskedBy, c2.MaskedBy)
	}
	if n := sentBytes(f.bodies[1].Request); n > storeLimit {
		t.Fatalf("run 1 sent %d bytes over %d", n, storeLimit)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openStore(t, dir)
	f2 := newFixture(t, scripted(
		toolReply("", callBlock("k1", "context_recall", fmt.Sprintf(`{"handle":%q}`, c1.OperationID))),
		reply("recalled", soma.StopEnd, nil),
	))
	_, res = storedRun(t, s, f2, stored{conv: first.ID, prompt: "quote one"})
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("run 2 = %+v failure = %+v", res, res.Failure)
	}
	if got := offeredTools(f2.bodies[0].Request); len(got) != 1 || got[0] != "context_recall" {
		t.Fatalf("run 2 tools = %v", got)
	}
	if got := toolResults(f2.bodies[0].Request.Messages)["c1"]; got != wantMask(5000, c1.OperationID) {
		t.Fatalf("run 2 sent %q", got)
	}
	if _, _, _, content := page(t, toolResults(f2.bodies[1].Request.Messages)["k1"]); content != body("one-", 5000) {
		t.Fatal("recall did not return the stored original")
	}
}

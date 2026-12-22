package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// The fixed mask texts of the masking contract, written out independently
// of the implementation.
func wantMask(size int, handle string) string {
	return fmt.Sprintf("[Callosum: this tool result was masked to save context; the original is kept unchanged. tool=read bytes=%d. "+
		"To read it, call context_recall with handle %q; it returns pages of at most 16384 bytes.]", size, handle)
}

func wantPageMask(handle string, offset int) string {
	return fmt.Sprintf("[Callosum: this recalled page was masked to save context; it has no handle of its own. "+
		"To read it again, call context_recall with handle %q and offset %d.]", handle, offset)
}

// body is n bytes of recognizable text that starts with tag.
func body(tag string, n int) string {
	return (tag + strings.Repeat("x", n))[:n]
}

// confirmedRead is an earlier read call with a retained result.
func confirmedRead(id, handle, content string) PriorCall {
	return PriorCall{
		CallID: id, Name: "read", Tool: "read", Arguments: json.RawMessage(`{"path":"` + id + `.txt"}`),
		State: CallConfirmed, Result: &PriorResult{Content: content}, Handle: handle,
	}
}

// pressured is a retained history of two turns: three reads of 3000, 3000
// and 100 bytes and a write of unknown effect, then one read of 3000 bytes.
func pressured() (prior []Turn, a, b, c, d string) {
	a, b, c, d = body("A-", 3000), body("B-", 3000), body("C-", 100), body("D-", 3000)
	prior = []Turn{
		{Prompt: "STANDING: keep vendor/ untouched", Answer: "first done", Outcome: "completed", Retained: true,
			Steering: []PriorSteering{{ID: "s1", Text: "STEER: and the changelog", Before: 1}},
			Replies: []PriorReply{
				{Text: "reading", Calls: []PriorCall{
					confirmedRead("ca", "op-a", a), confirmedRead("cb", "op-b", b), confirmedRead("cc", "op-c", c),
					{CallID: "cu", Name: "write", Tool: "write", Arguments: json.RawMessage(`{"path":"u.txt","content":"u"}`), State: CallUnknown, Handle: "op-u"},
				}},
				{Text: "first done"},
			}},
		{Prompt: "second", Answer: "second done", Outcome: "completed", Retained: true, Replies: []PriorReply{
			{Calls: []PriorCall{confirmedRead("cd", "op-d", d)}},
			{Text: "second done"},
		}},
	}
	return prior, a, b, c, d
}

// toolResults returns the text of each tool message by call ID.
func toolResults(msgs []soma.Message) map[string]string {
	out := map[string]string{}
	for _, m := range msgs {
		if m.Role == soma.RoleTool {
			out[m.CallID] = m.Text()
		}
	}
	return out
}

func offeredTools(req wire.Request) []string {
	var out []string
	for _, s := range req.Tools {
		out = append(out, s.Name)
	}
	return out
}

func contextEvents(rec *recorder) []ContextInfo {
	var out []ContextInfo
	for _, e := range rec.all() {
		if e.Kind == EventContext {
			out = append(out, e.Context)
		}
	}
	return out
}

func TestContextWithinItsLimitIsSentUnmaskedWithoutRecall(t *testing.T) {
	prior, a, b, c, d := pressured()
	f := newFixture(t, answering("ok"))
	s, rec := newFakeStore(), &recorder{}
	// One byte more than the context: no pressure.
	_, size, err := buildContext(prior, "", "do it", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: size, Call: handlerFor(s).call, Recorder: s}, rec.observe)
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v", res)
	}
	req := f.bodies[0].Request
	want := map[string]string{"ca": a, "cb": b, "cc": c, "cu": wantUnknown, "cd": d}
	if got := toolResults(req.Messages); !reflect.DeepEqual(got, want) {
		t.Fatalf("results were changed below the limit: %v", got)
	}
	if got := offeredTools(req); !slices.Equal(got, []string{"list", "read", "find", "grep", "code", "write", "edit", "shell"}) {
		t.Fatalf("tools = %v", got)
	}
	if len(s.starts[0].Masked) != 0 || len(contextEvents(rec)) != 0 {
		t.Fatalf("masks recorded below the limit: %+v", s.starts[0])
	}
}

func TestPressureMasksOldestLargeResultsInOneBatchAndKeepsEverythingElse(t *testing.T) {
	prior, _, _, c, d := pressured()
	f := newFixture(t, answering("ok"))
	s, rec := newFakeStore(), &recorder{}
	// The context is about 9.5 KB. Under 8000 the batch aims for 6000:
	// masking the two oldest large results is enough, the third stays.
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: 8000, Call: handlerFor(s).call, Recorder: s}, rec.observe)
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	req := f.bodies[0].Request
	assertMessages(t, req.Messages, []msgView{
		userV("STANDING: keep vendor/ untouched"),
		assistantV(textB("reading"), callB("ca", "read", `{"path":"ca.txt"}`), callB("cb", "read", `{"path":"cb.txt"}`),
			callB("cc", "read", `{"path":"cc.txt"}`), callB("cu", "write", `{"path":"u.txt","content":"u"}`)),
		resultV("ca", "read", wantMask(3000, "op-a"), false),
		resultV("cb", "read", wantMask(3000, "op-b"), false),
		resultV("cc", "read", c, false),
		resultV("cu", "write", wantUnknown, true),
		userV("[Callosum steering s1 from the user; it revises the objective of this work]\nSTEER: and the changelog"),
		assistantV(textB("first done")),
		userV("second"),
		assistantV(callB("cd", "read", `{"path":"cd.txt"}`)),
		resultV("cd", "read", d, false),
		assistantV(textB("second done")),
		userV("do it"),
	})
	if got := offeredTools(req); !slices.Equal(got, []string{"list", "read", "find", "grep", "code", "write", "edit", "shell", "context_recall"}) {
		t.Fatalf("tools = %v", got)
	}
	wantMasked := []MaskedResult{{Handle: "op-a", Bytes: 3000}, {Handle: "op-b", Bytes: 3000}}
	if !slices.Equal(s.starts[0].Masked, wantMasked) {
		t.Fatalf("recorded masks = %+v", s.starts[0].Masked)
	}
	sent := 0
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			sent += len(b.Text) + len(b.Args)
		}
	}
	want := []ContextInfo{{RequestID: s.starts[0].RequestID, Masked: 2, MaskedBytes: 6000, ContextBytes: sent, Limit: 8000}}
	if got := contextEvents(rec); !slices.Equal(got, want) || sent > 6000 {
		t.Fatalf("context events = %+v, want %+v", got, want)
	}
}

func TestRecordedMasksAreSentAgainWithoutNewMasksOrPressure(t *testing.T) {
	prior, a, b, _, d := pressured()
	prior[0].Replies[0].Calls[0].Result.Masked = true
	prior[0].Replies[0].Calls[0].Detail = `changed "x"` // safe metadata is carried into the mask
	prior[0].Replies[0].Calls[0].Result.IsError = true
	f := newFixture(t, answering("ok"))
	s := newFakeStore()
	// No tool grant and the default limit: the mask and the tool stay.
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, Recorder: s}, nil)
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	req := f.bodies[0].Request
	got := toolResults(req.Messages)
	wantA := `[Callosum: this tool result was masked to save context; the original is kept unchanged. tool=read bytes=3000 error=true (changed "x"). ` +
		`To read it, call context_recall with handle "op-a"; it returns pages of at most 16384 bytes.]`
	if got["ca"] != wantA || got["cb"] != b || got["cd"] != d || strings.Contains(got["ca"], a[:8]) {
		t.Fatalf("results = %v", got)
	}
	if names := offeredTools(req); !slices.Equal(names, []string{"context_recall"}) {
		t.Fatalf("tools = %v", names)
	}
	if len(s.starts[0].Masked) != 0 {
		t.Fatalf("an already recorded mask was recorded again: %+v", s.starts[0].Masked)
	}
}

var recallHeader = regexp.MustCompile(`^\[Callosum recall: handle=(\S+) tool=(\S+) offset=(\d+) bytes=(\d+) total_bytes=(\d+) (?:next_offset=(\d+)|end=true)\]$`)

// page splits a recall result into its header fields and content.
func page(t *testing.T, text string) (size, total, next int, content string) {
	t.Helper()
	head, content, ok := strings.Cut(text, "\n")
	m := recallHeader.FindStringSubmatch(head)
	if !ok || m == nil {
		t.Fatalf("recall result does not start with a header: %.200q", text)
	}
	size, _ = strconv.Atoi(m[4])
	total, _ = strconv.Atoi(m[5])
	next = -1
	if m[6] != "" {
		next, _ = strconv.Atoi(m[6])
	}
	return size, total, next, content
}

func recallCall(id, handle string, offset int) soma.Message {
	return toolReply("", callBlock(id, "context_recall", fmt.Sprintf(`{"handle":%q,"offset":%d}`, handle, offset)))
}

// TestRecallPagesReturnExactlyTheOriginal masks a 44 KB result of
// multi-byte text and has the model page through it. The pages are bounded,
// split on rune boundaries and concatenate to the original; an earlier page
// that pressure masks again gets no handle of its own and cannot be
// recalled.
func TestRecallPagesReturnExactlyTheOriginal(t *testing.T) {
	big := strings.Repeat("aé€𝄞-", 4000) // 11 bytes per repeat
	prior := []Turn{{Prompt: "read it", Answer: "read", Outcome: "completed", Retained: true, Replies: []PriorReply{
		{Calls: []PriorCall{confirmedRead("cbig", "op-big", big)}},
		{Text: "read"},
	}}}
	var pages []string
	var pageOps []string
	f := newFixture(t, nil)
	s := newFakeStore()
	f.stream = func(sess *session) {
		f.mu.Lock()
		n := f.streamPosts - 1
		last := f.bodies[n].Request.Messages[len(f.bodies[n].Request.Messages)-1]
		f.mu.Unlock()
		sess.start()
		switch {
		case n == 0:
			sess.done(recallCall("k0", "op-big", 0), nil)
		case n <= 3 && last.Role == soma.RoleTool && !last.IsError:
			_, _, next, content := page(t, last.Text())
			pages = append(pages, content)
			if next >= 0 {
				sess.done(recallCall(fmt.Sprintf("k%d", n), "op-big", next), nil)
				return
			}
			// Everything read. Now try what must be refused: the handle of a
			// recall operation, an unmasked result, and a bad offset.
			sess.done(toolReply("",
				callBlock("bad-page", "context_recall", fmt.Sprintf(`{"handle":%q}`, pageOps[0])),
				callBlock("bad-unknown", "context_recall", `{"handle":"op-nothing"}`),
				callBlock("bad-offset", "context_recall", `{"handle":"op-big","offset":2}`),
				callBlock("bad-end", "context_recall", `{"handle":"op-big","offset":44000}`)), nil)
		default:
			sess.done(reply("done", soma.StopEnd, nil), nil)
		}
	}
	s.hooks = map[string]func(){}
	// 30000: the 44 KB result is masked at once; the recalled pages then
	// grow the context past the limit again.
	rec := &recorder{}
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: 30000, Recorder: recordingOps(s, &pageOps)}, rec.observe)
	if res.Outcome != OutcomeCompleted || res.Text != "done" {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if got := strings.Join(pages, ""); got != big {
		t.Fatalf("the pages do not concatenate to the original: %d bytes of %d", len(got), len(big))
	}
	if len(pages) != 3 {
		t.Fatalf("read %d pages, want 3", len(pages))
	}
	for i, p := range pages {
		if len(p) > 16384 || !utf8.ValidString(p) || (i < 2 && len(p) < 16384-3) {
			t.Fatalf("page %d has %d bytes or splits a rune", i, len(p))
		}
	}
	if !slices.Equal(s.starts[0].Masked, []MaskedResult{{Handle: "op-big", Bytes: 44000}}) {
		t.Fatalf("first request masks = %+v", s.starts[0].Masked)
	}

	// The second page pushed the context over the limit: the first page was
	// masked again, by a mask that points at the original handle.
	lastReq := f.bodies[len(f.bodies)-1].Request
	results := toolResults(lastReq.Messages)
	if results["cbig"] != wantMask(44000, "op-big") || results["k0"] != wantPageMask("op-big", 0) {
		t.Fatalf("masks = %q, %q", results["cbig"], results["k0"])
	}
	if got := s.starts[2].Masked; len(got) != 1 || got[0].Handle != pageOps[0] || got[0].Bytes <= 16384 {
		t.Fatalf("the page mask was not recorded with its request: %+v", s.starts)
	}
	for id, want := range map[string]string{
		"bad-page":    `no masked tool result has handle "` + pageOps[0] + `" in this run's context`,
		"bad-unknown": `no masked tool result has handle "op-nothing" in this run's context`,
		"bad-offset":  "offset 2 does not start a page of this 44000-byte result",
		"bad-end":     "offset 44000 does not start a page of this 44000-byte result",
	} {
		if !strings.HasPrefix(results[id], want) || strings.Contains(results[id], "aé€") {
			t.Errorf("%s answered %.120q, want an error starting %q", id, results[id], want)
		}
	}
	for _, m := range lastReq.Messages {
		if m.Role == soma.RoleTool && strings.HasPrefix(m.CallID, "bad-") && !m.IsError {
			t.Errorf("%s is not an error result", m.CallID)
		}
	}
	// Recalls are ordinary recorded operations, and never reach a handler.
	var names []string
	for _, o := range s.opEnds {
		names = append(names, o.Name+"/"+string(o.Outcome))
	}
	wantOps := []string{"context_recall/ok", "context_recall/ok", "context_recall/ok",
		"context_recall/error", "context_recall/error", "context_recall/error", "context_recall/error"}
	if !slices.Equal(names, wantOps) {
		t.Fatalf("operations = %v", names)
	}
}

// opRecorder is a Recorder that also notes the IDs of context_recall
// operations in order.
type opRecorder struct {
	*fakeStore
	ops *[]string
}

func recordingOps(s *fakeStore, ops *[]string) Recorder { return opRecorder{s, ops} }

func (r opRecorder) BeginOperation(ctx context.Context, o OperationIntent) error {
	if o.Name == "context_recall" {
		r.mu.Lock()
		*r.ops = append(*r.ops, o.OperationID)
		r.mu.Unlock()
	}
	return r.fakeStore.BeginOperation(ctx, o)
}

// TestPressureInsideARunMasksEarlierResultsButNotTheNewestBatch reads three
// large files in one run. Each request masks only results the model has
// already answered.
func TestPressureInsideARunMasksEarlierResultsButNotTheNewestBatch(t *testing.T) {
	f := newFixture(t, scripted(
		toolReply("", callBlock("c1", "read", `{"path":"one"}`)),
		toolReply("", callBlock("c2", "read", `{"path":"two"}`)),
		toolReply("", callBlock("c3", "read", `{"path":"three"}`)),
		reply("done", soma.StopEnd, nil),
	))
	s := newFakeStore()
	h := &handler{fn: func(_ context.Context, _ string, args json.RawMessage) (string, error) {
		var a struct{ Path string }
		_ = json.Unmarshal(args, &a)
		return body(a.Path+"-", 5000), nil
	}}
	res := runDurable(t, f, Durable{RunID: "r", MaxContextBytes: 8000, Call: h.call, Recorder: s}, nil)
	if res.Outcome != OutcomeCompleted {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	ops := map[string]string{}
	for _, o := range s.intents {
		ops[o.CallID] = o.OperationID
	}
	one, two, three := body("one-", 5000), body("two-", 5000), body("three-", 5000)
	for i, want := range []map[string]string{
		{},
		{"c1": one}, // 5 KB: within the limit
		{"c1": wantMask(5000, ops["c1"]), "c2": two},                                    // the newest batch stays
		{"c1": wantMask(5000, ops["c1"]), "c2": wantMask(5000, ops["c2"]), "c3": three}, // and again
	} {
		if got := toolResults(f.bodies[i].Request.Messages); !reflect.DeepEqual(got, want) && (len(got) > 0 || len(want) > 0) {
			t.Fatalf("request %d results = %.300v", i+1, got)
		}
		offered := slices.Contains(offeredTools(f.bodies[i].Request), "context_recall")
		if offered != (i >= 2) {
			t.Fatalf("request %d offers context_recall: %t", i+1, offered)
		}
	}
	var masked [][]MaskedResult
	for _, st := range s.starts {
		masked = append(masked, st.Masked)
	}
	want := [][]MaskedResult{nil, nil, {{Handle: ops["c1"], Bytes: 5000}}, {{Handle: ops["c2"], Bytes: 5000}}}
	if !reflect.DeepEqual(masked, want) {
		t.Fatalf("masks per request = %+v", masked)
	}
}

func TestMaskRecordFailureSendsNothing(t *testing.T) {
	prior, _, _, _, _ := pressured()
	f := newFixture(t, func(_ *session) { t.Error("a request was sent without its mask record") })
	s := newFakeStore()
	s.failAt = "begin-request 1"
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: 8000, Call: handlerFor(s).call, Recorder: s}, nil)
	assertStoreFailure(t, res)
}

func TestContextThatMaskingCannotFitIsRefusedBeforeAnyRequest(t *testing.T) {
	prior, _, _, _, _ := pressured()
	// Every large result masked still leaves prompts, calls and small results.
	var le *LimitError
	err := CheckContext(600, prior, "next")
	if !asLimit(err, &le) || le.Limit != 600 || le.Masked != 3 || le.Size <= 600 || le.Size > 2000 {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "even with 3 more tool results masked") {
		t.Fatalf("message = %q", err)
	}
	f := newFixture(t, func(_ *session) { t.Error("over-limit context was sent") })
	s := newFakeStore()
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: 600, Call: handlerFor(s).call, Recorder: s}, nil)
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailLimit || res.Requests != 0 {
		t.Fatalf("result = %+v", res)
	}
	assertLog(t, s, nil)
	// Within reach of masking, the check passes.
	if err := CheckContext(8000, prior, "next"); err != nil {
		t.Fatalf("maskable context refused: %v", err)
	}
}

func TestMeasureAndPlanReportMasksWithoutRecordingThem(t *testing.T) {
	prior, _, _, _, _ := pressured()
	before, err := MeasureContext(prior)
	if err != nil {
		t.Fatal(err)
	}
	total := before[0].Bytes + before[1].Bytes
	if before[0].Masked != 0 || before[1].Masked != 0 {
		t.Fatalf("unmasked history measured as masked: %+v", before)
	}
	plan, err := PlanRelief(8000, prior, "")
	if err != nil {
		t.Fatal(err)
	}
	saved := 2 * (3000 - len(wantMask(3000, "op-a")))
	if want := (Relief{Results: 2, Bytes: 6000, Size: total - saved}); plan != want {
		t.Fatalf("plan = %+v, want %+v", plan, want)
	}
	if fits, _ := PlanRelief(total, prior, ""); fits != (Relief{Size: total}) {
		t.Fatalf("plan within the limit = %+v", fits)
	}
	if prior[0].Replies[0].Calls[0].Result.Masked {
		t.Fatal("planning changed the history")
	}

	prior[0].Replies[0].Calls[0].Result.Masked = true
	after, err := MeasureContext(prior)
	if err != nil {
		t.Fatal(err)
	}
	want := TurnSize{Bytes: before[0].Bytes - saved/2, Retained: true, Masked: 1, MaskedBytes: 3000}
	if after[0] != want || after[1] != before[1] {
		t.Fatalf("measured %+v, want %+v", after, want)
	}
}

func asLimit(err error, target **LimitError) bool { return errors.As(err, target) }

// sentBytes is the context a request carried, counted as the limit counts
// it: every text and argument, and the system prompt.
func sentBytes(req wire.Request) int {
	n := len(req.System)
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			n += len(b.Text) + len(b.Args)
		}
	}
	return n
}

// TestNewestBatchOverTheLimitIsMaskedAndRecalledWithinIt reads two 12 KB
// files in one reply under a 20000-byte limit. Sending both would exceed
// the limit, so the request masks the first newest result, which the model
// has not seen, and offers context_recall; the steering that arrived with
// the batch is sent in full. The model recalls the original from the
// handle, and no request ever exceeds the limit.
func TestNewestBatchOverTheLimitIsMaskedAndRecalledWithinIt(t *testing.T) {
	one, two := body("one-", 12000), body("two-", 12000)
	tree := newFakeTree()
	var opOne string
	f := newFixture(t, nil)
	f.stream = func(sess *session) {
		f.mu.Lock()
		n := f.streamPosts - 1
		f.mu.Unlock()
		sess.start()
		switch n {
		case 0:
			sess.done(toolReply("", callBlock("c1", "read", `{"path":"one"}`), callBlock("c2", "read", `{"path":"two"}`)), nil)
		case 1:
			sess.done(recallCall("k1", opOne, 0), nil)
		default:
			sess.done(reply("done", soma.StopEnd, nil), nil)
		}
	}
	tree.hooks["finish-op 1"] = func() { opOne = tree.intents[0].OperationID }
	tree.hooks["finish-op 2"] = func() { tree.steer(Steer{ID: "s1", Text: "STEER: only the first file matters"}) }
	h := &handler{fn: func(_ context.Context, _ string, args json.RawMessage) (string, error) {
		var a struct{ Path string }
		_ = json.Unmarshal(args, &a)
		return body(a.Path+"-", 12000), nil
	}}
	rec := &recorder{}
	d := Durable{RunID: "r", MaxContextBytes: 20000, Call: h.call, Recorder: tree, Inbox: tree}
	res := runDurable(t, f, d, rec.observe)
	if res.Outcome != OutcomeCompleted || res.Text != "done" {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if len(f.bodies) != 3 {
		t.Fatalf("sent %d requests, want 3", len(f.bodies))
	}
	for i, b := range f.bodies {
		if n := sentBytes(b.Request); n > 20000 {
			t.Fatalf("request %d sent %d bytes, over the 20000-byte limit", i+1, n)
		}
	}

	second := f.bodies[1].Request
	results := toolResults(second.Messages)
	if results["c1"] != wantMask(12000, opOne) || results["c2"] != two {
		t.Fatalf("request 2 results = %.200v", results)
	}
	last := second.Messages[len(second.Messages)-1]
	if last.Role != soma.RoleUser || last.Text() != "[Callosum steering s1 from the user; it revises the objective of this work]\nSTEER: only the first file matters" {
		t.Fatalf("request 2 does not end with the steering: %+v", last)
	}
	if got := offeredTools(second); !slices.Equal(got, []string{"list", "read", "find", "grep", "code", "write", "edit", "shell", "context_recall"}) {
		t.Fatalf("request 2 tools = %v", got)
	}
	if got := tree.starts[1]; !slices.Equal(got.Masked, []MaskedResult{{Handle: opOne, Bytes: 12000}}) || !slices.Equal(got.Steering, []string{"s1"}) {
		t.Fatalf("request 2 recorded %+v", got)
	}
	ev := contextEvents(rec)
	if len(ev) == 0 || ev[0].RequestID != tree.starts[1].RequestID || ev[0].ContextBytes != sentBytes(second) || ev[0].ContextBytes > 20000 {
		t.Fatalf("context events = %+v", ev)
	}

	// The recalled page is the recorded original; the masked result's
	// record was never changed.
	third := toolResults(f.bodies[2].Request.Messages)
	if _, _, next, content := page(t, third["k1"]); content != one || next != -1 {
		t.Fatalf("recall returned %d bytes, next %d", len(content), next)
	}
	if tree.opEnds[0].Result != one || tree.opEnds[1].Result != two {
		t.Fatal("the recorded results were changed")
	}
	// Recall replays nothing: the handler ran only the two reads.
	if got := h.invocations(); len(got) != 2 {
		t.Fatalf("handler calls = %v", got)
	}
	// The page is not masked, and the masked result stays masked.
	if third["c1"] != wantMask(12000, opOne) || strings.Contains(third["k1"], "[Callosum: this") {
		t.Fatalf("request 3 results = %.200v", third)
	}
}

// TestNewestRecallPagesThatCannotFitFailBeforeTheRequest recalls two pages
// of a masked result in one reply under a limit that cannot carry both.
// Pages are never masked in the batch that returns them, as that would only
// ask for the same page again, so the run fails with a limit before the
// next request is recorded or sent; the recall operations stay settled.
func TestNewestRecallPagesThatCannotFitFailBeforeTheRequest(t *testing.T) {
	big := body("big-", 44000)
	prior := []Turn{{Prompt: "read it", Answer: "read", Outcome: "completed", Retained: true, Replies: []PriorReply{
		{Calls: []PriorCall{confirmedRead("cbig", "op-big", big)}},
		{Text: "read"},
	}}}
	prior[0].Replies[0].Calls[0].Result.Masked = true
	f := newFixture(t, scripted(
		toolReply("", callBlock("k0", "context_recall", `{"handle":"op-big","offset":0}`), callBlock("k1", "context_recall", `{"handle":"op-big","offset":16384}`)),
		reply("never", soma.StopEnd, nil),
	))
	s := newFakeStore()
	res := runDurable(t, f, Durable{RunID: "r", Prior: prior, MaxContextBytes: 20000, Recorder: s}, nil)
	if res.Outcome != OutcomeFailed || res.Failure == nil || res.Failure.Category != FailLimit || res.Requests != 1 {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if !strings.Contains(res.Failure.Message, "over the context limit of 20000 bytes") {
		t.Fatalf("failure = %q", res.Failure.Message)
	}
	if len(f.bodies) != 1 {
		t.Fatalf("sent %d requests, want 1", len(f.bodies))
	}
	assertLog(t, s, []string{
		"begin-request 1",
		"finish-request completed reported tool_calls usage=10/2",
		"begin-op k0 context_recall allowed path=",
		"finish-op context_recall allowed ok dispatched=true shell= exit=nil changed=",
		"begin-op k1 context_recall allowed path=",
		"finish-op context_recall allowed ok dispatched=true shell= exit=nil changed=",
	})
}

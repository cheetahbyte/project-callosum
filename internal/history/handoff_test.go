package history

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// handoff begins a handoff of conversation src from workspace /ws.
func handoff(s *Store, src string) (*Pending, error) {
	return s.Begin(context.Background(), bind("/ws"), "", "carry on", Options{ClientRequest: randomID(), HandoffOf: src})
}

// TestHandoffRecordQuotesInstructionsAndOmitsPayloads builds the record of
// a retained, steered run that wrote a file and a later turn: prompts,
// delivered steering, the tool record and the latest answer appear exactly;
// reply text, arguments, results, the partial answer and steering that was
// never delivered do not, and the sizes account for every part.
func TestHandoffRecordQuotesInstructionsAndOmitsPayloads(t *testing.T) {
	const (
		replyText   = "REPLY-TEXT-SECRET"
		argument    = "ARGUMENT-SECRET"
		result      = "RESULT-SECRET"
		partial     = "PARTIAL-ANSWER-SECRET"
		undelivered = "UNDELIVERED-STEER"
	)
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := retain(t, s, "", "PROMPT-ONE", agentRun)
	delivered := steer(t, s, p, "DELIVERED-STEER")
	req := randomID()
	must(t, p.BeginRequest(ctx, req, 1, delivered.ID))
	must(t, p.FinishRequest(ctx, req, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &ReplyRecord{
		Text: replyText, Calls: []ReplyCall{call(0, "w1", "write", `{"path":"a.txt","content":"`+argument+`"}`)},
	}}))
	op := intent(t, p, req, "w1", "write", "allowed", 0)
	settle(t, p, op, Settlement{
		Outcome: "ok", Effect: "confirmed", Result: &Result{Content: result},
		Change: &Change{Path: "a.txt", Created: true, After: Digest{SHA256: strings.Repeat("f", 64), Size: 3}},
	})
	steer(t, s, p, undelivered)
	must(t, p.Finish(ctx, partial, "cancelled"))
	closePending(t, p)
	turn(t, s, bind("/ws"), p.ID, "PROMPT-TWO", "LATEST", "completed")

	h, err := handoff(s, p.ID[:8])
	must(t, err)
	t.Cleanup(func() { closePending(t, h) })
	body := "\n\nEarlier turn 1 [cancelled]\nuser: PROMPT-ONE\nsteer: DELIVERED-STEER\n" +
		`- tool=write state=confirmed changed "a.txt"` + "\n" +
		"[Callosum: this execution ended cancelled without a completed answer; nothing from it will run again]" +
		"\n\nEarlier turn 2 [completed]\nuser: PROMPT-TWO" +
		"\n\nLatest answer (turn 2, completed):\nLATEST"
	record := h.Snapshot
	header, ok := strings.CutSuffix(record, body)
	if !ok || !strings.HasPrefix(header, "[Callosum handoff record of conversation "+p.ID+",") ||
		!strings.Contains(header, "It covers 2 earlier turn(s)") || !strings.Contains(header, "other than the latest (21 bytes)") {
		t.Fatalf("record:\n%s", record)
	}
	for _, secret := range []string{replyText, argument, result, partial, undelivered} {
		if strings.Contains(record, secret) {
			t.Errorf("record holds %s", secret)
		}
	}
	want := HandoffSizes{
		Prompts: len("PROMPT-ONE") + len("DELIVERED-STEER") + len("PROMPT-TWO"),
		Tools:   len(`- tool=write state=confirmed changed "a.txt"`),
		Answer:  len("LATEST"),
		Record:  len(record),
	}
	if h.handoff != want {
		t.Errorf("sizes = %+v, want %+v", h.handoff, want)
	}
	if h.HandoffOf != p.ID || len(h.Prior) != 0 || h.FollowsRunID != "" {
		t.Errorf("handoff turn = %+v", h)
	}
	if rec := inspect(t, s, h.RunID); rec.HandoffOf != p.ID || rec.SnapshotBytes != len(record) {
		t.Errorf("record of the new run: handoff_of %q snapshot %d", rec.HandoffOf, rec.SnapshotBytes)
	}
}

// TestHandoffOfHandoffKeepsEarlierRecord hands off a conversation that was
// itself handed off: its first turn's record is quoted, so the original
// standing instructions survive.
func TestHandoffOfHandoffKeepsEarlierRecord(t *testing.T) {
	s := open(t, t.TempDir())
	first := turn(t, s, bind("/ws"), "", "ORIGINAL-INSTRUCTION", "done", "completed")
	h, err := handoff(s, first.ID)
	must(t, err)
	must(t, h.Finish(context.Background(), "carried", "completed"))
	closePending(t, h)
	again, err := handoff(s, h.ID)
	must(t, err)
	t.Cleanup(func() { closePending(t, again) })
	if !strings.Contains(again.Snapshot, "context this turn was sent with:\n"+h.Snapshot+"\nuser: carry on") ||
		again.handoff.Context != len(h.Snapshot) {
		t.Fatalf("second record:\n%s", again.Snapshot)
	}
}

// TestHandoffRefusesHeldOrDelegatingSource refuses a source whose lock a
// live owner holds and a source with an unsettled delegated run, recording
// nothing; once the child settles the handoff is accepted.
func TestHandoffRefusesHeldOrDelegatingSource(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	live := begin(t, s, "", "still working", textRun)
	conversations := count(t, dir, "conversations")
	if _, err := handoff(s, live.ID); !errors.Is(err, ErrHandoffLive) || count(t, dir, "conversations") != conversations {
		t.Fatalf("live source: %v", err)
	}

	r := root(t, s, allowAll())
	child := admit(t, r, 1, false)
	must(t, r.Finish(ctx, "root done", "completed"))
	closePending(t, r)
	conversations = count(t, dir, "conversations")
	if _, err := handoff(s, r.ID); !errors.Is(err, ErrHandoffDelegating) {
		t.Fatalf("source with an unsettled child: %v", err)
	}
	if n := count(t, dir, "conversations"); n != conversations || s.Failed() {
		t.Fatalf("refusals recorded %d conversations (failed %t)", n-conversations, s.Failed())
	}
	must(t, child.Pending.Finish(ctx, "child done", "completed"))
	h, err := handoff(s, r.ID)
	must(t, err)
	closePending(t, h)
}

// TestHandoffRequestTargetsDeduplicate reports a resent handoff and refuses
// its request ID for a new conversation or a handoff of another source.
func TestHandoffRequestTargetsDeduplicate(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	a := turn(t, s, bind("/ws"), "", "A", "a", "completed")
	b := turn(t, s, bind("/ws"), "", "B", "b", "completed")
	o := Options{ClientRequest: "req-h", HandoffOf: a.ID}
	h, err := s.Begin(ctx, bind("/ws"), "", "go", o)
	must(t, err)
	closePending(t, h)
	var dup *DuplicateError
	if _, err := s.Begin(ctx, bind("/ws"), "", "go", o); !errors.As(err, &dup) || dup.RunID != h.RunID {
		t.Fatalf("resend: %v", err)
	}
	for _, other := range []Options{
		{ClientRequest: "req-h"},
		{ClientRequest: "req-h", HandoffOf: b.ID},
	} {
		if _, err := s.Begin(ctx, bind("/ws"), "", "go", other); !errors.Is(err, ErrInvalid) {
			t.Errorf("reuse for %+v: %v", other, err)
		}
	}
}

func TestVersionSixStoreMigratesWithoutHandoffs(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:6])
	must(t, err)
	conv, run := strings.Repeat("c", idLen), strings.Repeat("1", idLen)
	execAll(t, old.db,
		stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1)", []any{conv, bind("/ws").Endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 1, 3, 'completed')", []any{run, conv}},
		stmt{"INSERT INTO messages VALUES (?, 1, ?, 'user', 'task', 1)", []any{conv, run}},
		stmt{"INSERT INTO messages VALUES (?, 2, ?, 'assistant', 'done', 3)", []any{conv, run}},
		stmt{`INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq, client_request_id)
VALUES (?, 'agent', 'inst', 'local', 'user', 1, 'soma', 'completed', 2, 'req-1')`, []any{run}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'read_only', 'workspace', '/ws', 1, 'bob', 'cli_flag', 'run', 1)", []any{strings.Repeat("3", idLen), run}},
	)
	closeStore(t, old)
	tables := []string{"conversations", "runs", "messages", "work_runs", "grants"}
	dump := columnDump(t, dir, tables...)
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) || v != latestVersion {
		t.Fatalf("version = %d", v)
	}
	if after := dump(); after != before {
		t.Fatalf("migration changed data:\nbefore %s\nafter  %s", before, after)
	}
	if rec := inspect(t, s, run); rec.HandoffOf != "" || rec.Outcome != "completed" {
		t.Fatalf("migrated run = %+v", rec)
	}
	// A prompt accepted before handoffs existed still deduplicates as one.
	var dup *DuplicateError
	if _, resent := s.Begin(ctx, bind("/ws"), "", "task", Options{ClientRequest: "req-1"}); !errors.As(resent, &dup) || dup.RunID != run {
		t.Fatalf("resent migrated prompt: %v", err)
	}
	h, err := handoff(s, conv)
	must(t, err)
	t.Cleanup(func() { closePending(t, h) })
	if !strings.HasSuffix(h.Snapshot, "Earlier turn 1 [completed]\nuser: task\n\nLatest answer (turn 1, completed):\ndone") {
		t.Fatalf("record of a migrated conversation:\n%s", h.Snapshot)
	}
}

// TestHandoffSwitchesModelOnlyWhenAllowed binds the new conversation of a
// handoff to another model only with Options.HandoffModel, never to another
// endpoint or upstream, and leaves the source bound as it was.
func TestHandoffSwitchesModelOnlyWhenAllowed(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	src := turn(t, s, bind("/ws"), "", "ORIGINAL-INSTRUCTION", "done", "completed")
	if conv, model, err := s.BoundModel(ctx, "/ws", src.ID[:8]); err != nil || conv != src.ID || model != "m1" {
		t.Fatalf("BoundModel = %q %q %v", conv, model, err)
	}
	if _, _, err := s.BoundModel(ctx, "/other", src.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("BoundModel in another workspace: %v", err)
	}
	other := bind("/ws")
	other.Model = "m2"
	conversations := count(t, dir, "conversations")
	o := opts(textRun)
	o.HandoffOf = src.ID
	if _, err := s.Begin(ctx, other, "", "carry on", o); !errors.Is(err, ErrMismatch) {
		t.Fatalf("another model without HandoffModel: %v", err)
	}
	for _, change := range []func(*Binding){
		func(b *Binding) { b.Endpoint = "http://other/v1" },
		func(b *Binding) { b.Upstream = "anthropic" },
	} {
		b := other
		change(&b)
		allowed := opts(textRun)
		allowed.HandoffOf, allowed.HandoffModel = src.ID, true
		if _, err := s.Begin(ctx, b, "", "carry on", allowed); !errors.Is(err, ErrMismatch) {
			t.Errorf("binding %+v with HandoffModel: %v, want ErrMismatch", b, err)
		}
	}
	if n := count(t, dir, "conversations"); n != conversations {
		t.Fatalf("refusals recorded %d conversations", n-conversations)
	}
	o = opts(textRun)
	o.HandoffOf, o.HandoffModel = src.ID, true
	h, err := s.Begin(ctx, other, "", "carry on", o)
	must(t, err)
	if !strings.Contains(h.Snapshot, "ORIGINAL-INSTRUCTION") {
		t.Errorf("record:\n%s", h.Snapshot)
	}
	must(t, h.Finish(ctx, "carried", "completed"))
	closePending(t, h)
	if _, model, err := s.BoundModel(ctx, "/ws", h.ID); err != nil || model != "m2" {
		t.Errorf("new conversation bound to %q, %v", model, err)
	}
	if _, err := s.Begin(ctx, bind("/ws"), h.ID, "next", opts(textRun)); !errors.Is(err, ErrMismatch) {
		t.Errorf("continuing the new conversation with the old model: %v", err)
	}
	turn(t, s, other, h.ID, "next", "ok", "completed")
	turn(t, s, bind("/ws"), src.ID, "source goes on", "ok", "completed")
}

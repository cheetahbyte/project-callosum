package history

import (
	"errors"
	"testing"
)

func TestTranscript(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := open(t, dir)
	first := retain(t, s, "", "first", agentRun)
	reply(t, first, 1, ReplyRecord{Text: "internal", Calls: []ReplyCall{call(0, "c", "read", `{}`)}})
	must(t, first.Finish(ctx, "partial", "cancelled"))
	closePending(t, first)
	second := begin(t, s, first.ID, "second", agentRun)
	steer(t, s, second, "more")
	id, turns, err := s.Transcript(ctx, "/ws", first.ID[:8])
	must(t, err)
	if id != first.ID || len(turns) != 2 || turns[0].RunID != first.RunID || turns[0].Prompt != "first" ||
		turns[0].Outcome != "cancelled" || turns[0].Answer != "partial" || turns[1].RunID != second.RunID ||
		turns[1].Outcome != OutcomeUnfinished || len(turns[1].Steering) != 1 ||
		turns[1].Steering[0].Content != "more" || turns[1].Steering[0].State != SteeringPending {
		t.Fatalf("transcript = %s %+v", id, turns)
	}
	if _, _, err = s.Transcript(ctx, "/elsewhere", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other workspace: %v", err)
	}
	abandon(t, second)
	closeStore(t, s)
	// A display read does not decode retained tool calls. Full reconstruction
	// must still fail closed on the same malformed payload.
	execAll(t, rawDB(t, dir), stmt{`UPDATE context_replies SET calls = '[' WHERE run_id = ?`, []any{first.RunID}})
	s = open(t, dir)
	defer closeStore(t, s)
	if _, err = s.Show(ctx, "/ws", id); err == nil {
		t.Fatal("Show accepted malformed retained context")
	}
	_, turns, err = s.Transcript(ctx, "/ws", id)
	must(t, err)
	if len(turns) != 2 || turns[0].Answer != "partial" {
		t.Fatalf("transcript = %+v", turns)
	}
}

// Compare display reads with full reconstruction on the same saved history,
// excluding process startup, store setup and JSON encoding.
func BenchmarkTranscript(b *testing.B) {
	ctx := b.Context()
	s, err := Open(ctx, b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	id := ""
	for range 100 {
		p, err := s.Begin(ctx, bind("/ws"), id, "prompt", opts(agentRun))
		if err != nil {
			b.Fatal(err)
		}
		id = p.ID
		if err := p.Finish(ctx, "answer", "completed"); err != nil {
			b.Fatal(err)
		}
		if err := p.Close(); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			if _, err := s.Show(ctx, "/ws", id); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("display", func(b *testing.B) {
		for b.Loop() {
			if _, _, err := s.Transcript(ctx, "/ws", id); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestLegacyTranscriptRequiresMatchingTerminalReply(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	defer closeStore(t, s)
	for _, tc := range []struct {
		combined string
		split    bool
	}{{"Checking…Done!", true}, {"Checking…Other", false}, {"Done!", false}} {
		p := retain(t, s, "", "ask", agentRun)
		reply(t, p, 1, ReplyRecord{Text: "Checking…"})
		reply(t, p, 2, ReplyRecord{Text: "Done!"})
		must(t, p.Finish(ctx, tc.combined, "completed"))
		closePending(t, p)
		_, turns, err := s.Transcript(ctx, "/ws", p.ID)
		must(t, err)
		ends := turns[0].CommentaryEnds
		if tc.split && (len(ends) != 1 || ends[0] != len("Checking…")) || !tc.split && len(ends) != 0 {
			t.Fatalf("%q: %v", tc.combined, ends)
		}
	}
}

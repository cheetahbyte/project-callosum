package history

import (
	"errors"
	"slices"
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

// A turn counts its operations by tool and action in first-use order. An
// operation that did not succeed is failed, one that may have taken effect
// is unknown, and none is both. Records from before actions were saved keep
// their counts.
func TestTranscriptSummarizesActivityOfOldAndNewRecords(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := openWith(ctx, dir, migrations[:31])
	must(t, err)
	old := begin(t, s, "", "old", agentRun)
	req := request(t, old, 1, Usage{})
	two := 2
	settle := func(outcome, effect string) *Settlement { return &Settlement{Outcome: outcome, Effect: effect} }
	operation(t, old, req, "shell", "allowed", nil, settle("ok", "untracked"))
	operation(t, old, req, "computer_desktop", "allowed", nil, settle("ok", "none"))
	operation(t, old, req, "shell", "allowed", nil, &Settlement{Outcome: "ok", Effect: "untracked", ShellStatus: "exited", ExitCode: &two})
	operation(t, old, req, "shell", "allowed", nil, settle("error", "untracked"))
	operation(t, old, req, "shell", "allowed", nil, settle("cancelled", "unknown"))
	operation(t, old, req, "shell", "allowed", nil, settle("cancelled", "none"))
	operation(t, old, req, "computer_desktop", "rejected", nil, settle("rejected", "none"))
	operation(t, old, req, "computer_desktop", "allowed", nil, settle("error", "unknown"))
	operation(t, old, req, "computer_desktop", "allowed", nil, nil) // never settled
	must(t, old.Finish(ctx, "done", "completed"))
	closePending(t, old)
	closeStore(t, s)

	s = open(t, dir)
	defer closeStore(t, s)
	next := begin(t, s, old.ID, "new", agentRun)
	req = request(t, next, 1, Usage{})
	for _, action := range []string{"screenshot", "click", "screenshot"} {
		id := randomID()
		must(t, next.BeginOperation(ctx, Intent{ID: id, RequestID: req, CallID: id, Tool: "computer_desktop", Action: action, Decision: "allowed"}))
		must(t, next.FinishOperation(ctx, id, *settle("ok", "none")))
	}
	must(t, next.Finish(ctx, "done", "completed"))
	closePending(t, next)
	idle := begin(t, s, old.ID, "just talk", agentRun)
	must(t, idle.Finish(ctx, "hi", "completed"))
	closePending(t, idle)

	_, turns, err := s.Transcript(ctx, "/ws", old.ID)
	must(t, err)
	want := [][]ToolActivity{
		{{Tool: "shell", Count: 5, Failed: 3, Unknown: 1}, {Tool: "computer_desktop", Count: 4, Failed: 1, Unknown: 2}},
		{{Tool: "computer_desktop", Action: "screenshot", Count: 2}, {Tool: "computer_desktop", Action: "click", Count: 1}},
		nil,
	}
	if len(turns) != len(want) {
		t.Fatalf("%d turns", len(turns))
	}
	for i := range want {
		if !slices.Equal(turns[i].ActivitySummary, want[i]) {
			t.Errorf("turn %d: %+v, want %+v", i, turns[i].ActivitySummary, want[i])
		}
	}
}

// Only a known desktop action is saved: any other text could be private.
func TestOperationActionMustBeAKnownDesktopAction(t *testing.T) {
	s := open(t, t.TempDir())
	defer closeStore(t, s)
	p := begin(t, s, "", "go", agentRun)
	req := request(t, p, 1, Usage{})
	for _, in := range []Intent{
		{Tool: "computer_desktop", Action: "private text"},
		{Tool: "computer_desktop", Action: "release"},
		{Tool: "shell", Action: "click"},
	} {
		in.ID, in.RequestID, in.CallID, in.Decision = randomID(), req, "c", "allowed"
		if err := p.BeginOperation(t.Context(), in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s %q: %v", in.Tool, in.Action, err)
		}
	}
	abandon(t, p)
}

func TestTranscriptNamesTheFilesEachTurnChanged(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := open(t, dir)
	defer closeStore(t, s)
	first := begin(t, s, "", "write", agentRun)
	req := request(t, first, 1, Usage{})
	operation(t, first, req, "write", "allowed", nil, edit("b.txt", nil, digest("b", 1)))
	operation(t, first, req, "write", "allowed", nil, edit("a.txt", nil, digest("a", 1)))
	operation(t, first, req, "write", "allowed", nil, &Settlement{Outcome: "error", Effect: "none"})
	must(t, first.Finish(ctx, "done", "completed"))
	closePending(t, first)
	talk := begin(t, s, first.ID, "just talk", agentRun)
	must(t, talk.Finish(ctx, "hi", "completed"))
	closePending(t, talk)

	_, turns, err := s.Transcript(ctx, "/ws", first.ID)
	must(t, err)
	if len(turns) != 2 || !slices.Equal(turns[0].ChangedPaths, []string{"a.txt", "b.txt"}) || turns[1].ChangedPaths != nil {
		t.Errorf("changed paths: %+v", turns)
	}
}

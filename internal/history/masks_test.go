package history

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func readRun(t *testing.T, s *Store, content string) (*Pending, string) {
	t.Helper()
	p := retain(t, s, "", "read it", agentRun)
	req := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{call(0, "c1", "read", `{"path":"big.txt"}`)}})
	op := intent(t, p, req, "c1", "read", "allowed", 0)
	settle(t, p, op, ok(content))
	reply(t, p, 2, ReplyRecord{Text: "read"})
	must(t, p.Finish(context.Background(), "read", "completed"))
	must(t, p.Close())
	return p, op
}

func firstCall(t *testing.T, turns []Turn) Call {
	t.Helper()
	if len(turns) == 0 || len(turns[0].Replies) == 0 || len(turns[0].Replies[0].Calls) == 0 {
		t.Fatalf("no call in the first turn of %+v", turns)
	}
	return turns[0].Replies[0].Calls[0]
}

func TestMaskIsRecordedWithItsRequestAndNeverChangesTheOriginal(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	content := strings.Repeat("PAYLOAD-", 400)
	first, op := readRun(t, s, content)
	originals := []string{"context_results", "operations", "reply_calls"}
	before := dumpTables(t, dir, originals...)

	second := retain(t, s, first.ID, "next", agentRun)
	if c := firstCall(t, second.Prior); c.MaskedBy != "" || c.OperationID != op || c.Result.Content != content {
		t.Fatalf("the unmasked result is %+v", c)
	}
	req := randomID()
	must(t, second.BeginRequestMasked(ctx, req, 1, nil, nil, []Mask{{OperationID: op, Bytes: len(content)}}))
	must(t, second.FinishRequest(ctx, req, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &ReplyRecord{Text: "ok"}}))
	must(t, second.Finish(ctx, "ok", "completed"))
	must(t, second.Close())
	if after := dumpTables(t, dir, originals...); after != before {
		t.Fatalf("masking changed stored originals:\nbefore %s\nafter  %s", before, after)
	}
	closeStore(t, s)

	s = open(t, dir)
	turns, err := s.Show(ctx, "/ws", first.ID)
	must(t, err)
	c := firstCall(t, turns)
	if c.MaskedBy != req || c.Result == nil || c.Result.Content != content || c.State != CallConfirmed {
		t.Fatalf("after a reopen the call is %+v", c)
	}
	rec := inspect(t, s, first.RunID)
	if len(rec.Calls) != 1 || rec.Calls[0].MaskedBy != req {
		t.Fatalf("inspection shows %+v", rec.Calls)
	}
	third := retain(t, s, first.ID, "again", agentRun)
	if got := firstCall(t, third.Prior).MaskedBy; got != req {
		t.Fatalf("a later run sees masked_by=%q", got)
	}
}

func TestMaskIsScopedToItsConversationAndSettledResults(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	_, foreign := readRun(t, s, "FOREIGN-PAYLOAD")
	own, op := readRun(t, s, "OWN-PAYLOAD")

	p := retain(t, s, own.ID, "next", agentRun)
	req := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{call(0, "c9", "read", `{"path":"a"}`)}})
	unsettled := intent(t, p, req, "c9", "read", "allowed", 0)
	before := dumpAll(t, dir)
	for name, masks := range map[string][]Mask{
		"another conversation": {{OperationID: foreign, Bytes: 15}},
		"unknown operation":    {{OperationID: randomID(), Bytes: 15}},
		"unsettled operation":  {{OperationID: unsettled, Bytes: 15}},
		"no size":              {{OperationID: op, Bytes: 0}},
		"malformed handle":     {{OperationID: "not an id", Bytes: 15}},
		"twice in one request": {{OperationID: op, Bytes: 11}, {OperationID: op, Bytes: 11}},
	} {
		if err := p.BeginRequestMasked(ctx, randomID(), 2, nil, nil, masks); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if after := dumpAll(t, dir); after != before {
		t.Fatalf("a refused mask left rows behind:\nbefore %s\nafter  %s", before, after)
	}
	if s.Failed() {
		t.Fatal("a refused mask failed the store")
	}

	next := randomID()
	must(t, p.BeginRequestMasked(ctx, next, 2, nil, nil, []Mask{{OperationID: op, Bytes: 11}}))
	must(t, p.FinishRequest(ctx, next, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &ReplyRecord{Text: "ok"}}))
	again := randomID()
	if err := p.BeginRequestMasked(ctx, again, 3, nil, nil, []Mask{{OperationID: op, Bytes: 11}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("masking a masked result again: %v", err)
	}
	if got := dumpTables(t, dir, "context_masks"); strings.Contains(got, "PAYLOAD") || strings.Count(got, op) != 1 {
		t.Fatalf("the mask table holds a payload or not exactly one mask:\n%s", got)
	}
}

func TestVersionSevenStoreMigratesWithoutMasks(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:7])
	must(t, err)
	// Seed the version-7 shape explicitly: the current retained settlement
	// checks the Code Mode parent column, which did not exist then.
	p := retain(t, old, "", "read it", agentRun)
	req := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{call(0, "c1", "read", `{"path":"big.txt"}`)}})
	op := intent(t, p, req, "c1", "read", "allowed", 0)
	settle(t, p, op, Settlement{Outcome: "ok", Effect: "none"})
	reply(t, p, 2, ReplyRecord{Text: "read"})
	must(t, p.Finish(ctx, "read", "completed"))
	closePending(t, p)
	closeStore(t, old)
	execClosed(t, dir, stmt{"INSERT INTO context_results (operation_id, run_id, content, is_error) VALUES (?, ?, ?, 0)", []any{op, p.RunID, "KEPT"}})
	conv := p.ID
	dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) || v != latestVersion {
		t.Fatalf("version = %d", v)
	}
	if got := dumpTables(t, dir, "context_masks"); got != "context_masks:\n" {
		t.Fatalf("migration added masks:\n%s", got)
	}
	if after := dump(); after != before {
		t.Fatalf("migration changed data:\nbefore %s\nafter  %s", before, after)
	}
	turns, err := s.Show(ctx, "/ws", conv)
	must(t, err)
	if c := firstCall(t, turns); c.OperationID != op || c.MaskedBy != "" || c.Result.Content != "KEPT" {
		t.Fatalf("migrated call = %+v", c)
	}
}

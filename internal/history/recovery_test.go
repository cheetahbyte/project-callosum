package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// retain begins a run that retains context.
func retain(t *testing.T, s *Store, id, prompt string, tools bool) *Pending {
	t.Helper()
	p, err := s.Begin(context.Background(), bind("/ws"), id, prompt, Options{Tools: tools, Retain: true, ClientRequest: randomID()})
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	t.Cleanup(func() { closePending(t, p) })
	return p
}

// reply records request number n settled with reply r and returns its ID.
func reply(t *testing.T, p *Pending, n int, r ReplyRecord) string {
	t.Helper()
	ctx := context.Background()
	id := randomID()
	must(t, p.BeginRequest(ctx, id, n))
	must(t, p.FinishRequest(ctx, id, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &r}))
	return id
}

func call(pos int, id, tool, args string) ReplyCall {
	return ReplyCall{Position: pos, CallID: id, Tool: tool, Name: tool, Arguments: json.RawMessage(args)}
}

// intent records an operation intent for a reply call and returns its ID.
func intent(t *testing.T, p *Pending, req, callID, tool, decision string, pos int) string {
	t.Helper()
	id := randomID()
	must(t, p.BeginOperation(context.Background(), Intent{
		ID: id, RequestID: req, CallID: callID, Tool: tool, Decision: decision, Position: pos, ArgsSHA256: strings.Repeat("a", 64),
	}))
	return id
}

func settle(t *testing.T, p *Pending, op string, st Settlement) {
	t.Helper()
	must(t, p.FinishOperation(context.Background(), op, st))
}

func ok(content string) Settlement {
	return Settlement{Outcome: "ok", Effect: "none", Result: &Result{Content: content}}
}

// dumpTables renders the named tables, for byte-level comparison.
func dumpTables(t *testing.T, dir string, tables ...string) string {
	t.Helper()
	db := rawDB(t, dir)
	var b strings.Builder
	for _, table := range tables {
		fmt.Fprintf(&b, "%s:\n%s", table, dumpTable(t, db, table))
	}
	return b.String()
}

func dumpAll(t *testing.T, dir string) string {
	t.Helper()
	return dumpTables(t, dir, tableNames(t, rawDB(t, dir))...)
}

// states renders call states as "position:callID=state" items.
func states(calls []Call) string {
	var parts []string
	for _, c := range calls {
		parts = append(parts, fmt.Sprintf("%d:%s=%s", c.Position, c.CallID, c.State))
	}
	return strings.Join(parts, " ")
}

func recoverAll(t *testing.T, s *Store) ([]Recovery, []RunError) {
	t.Helper()
	recs, fails, err := s.Recover(context.Background())
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return recs, fails
}

type stmt struct {
	sql  string
	args []any
}

// execAll runs each statement on its own: the driver does not spread
// arguments across the statements of a multi-statement string.
func execAll(t *testing.T, db *sql.DB, stmts ...stmt) {
	t.Helper()
	for _, s := range stmts {
		if _, err := db.ExecContext(t.Context(), s.sql, s.args...); err != nil {
			t.Fatalf("%s: %v", s.sql, err)
		}
	}
}

func abandon(t *testing.T, p *Pending) {
	t.Helper()
	closePending(t, p) // the owner is gone: no Finish, lock released
}

func TestVersionTwoStoreMigratesAndKeepsWorkHistory(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:2])
	must(t, err)
	conv, run, grant, req := strings.Repeat("c", idLen), strings.Repeat("1", idLen), strings.Repeat("2", idLen), strings.Repeat("3", idLen)
	done, unsettled := strings.Repeat("4", idLen), strings.Repeat("5", idLen)
	execAll(t, old.db,
		stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1)", []any{conv, bind("/ws").Endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at) VALUES (?, ?, 1, 1)", []any{run, conv}},
		stmt{"INSERT INTO messages VALUES (?, 1, ?, 'user', 'v2 prompt', 1)", []any{conv, run}},
		stmt{"INSERT INTO work_runs VALUES (?, 'agent', 'inst', 'local', 'user', 1, 'soma', 'running', 9)", []any{run}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'allow_write', 'workspace', '/ws', 1, 'bob', 'cli_flag', 'run', 1)", []any{grant, run}},
		stmt{"INSERT INTO model_requests (id, run_id, seq, number, started_at, finished_at, outcome, upstream) VALUES (?, ?, 2, 1, 1, 2, 'completed', 'reported')", []any{req, run}},
		stmt{`INSERT INTO operations (id, run_id, seq, request_id, call_id, tool, decision, grant_id, started_at, settled_at, outcome, effect)
VALUES (?, ?, 3, ?, 'call_1', 'write', 'allowed', ?, 2, 3, 'ok', 'confirmed')`, []any{done, run, req, grant}},
		stmt{"INSERT INTO workspace_changes VALUES (?, ?, 4, 'a.txt', 1, NULL, NULL, ?, 5)", []any{done, run, strings.Repeat("f", 64)}},
		stmt{`INSERT INTO operations (id, run_id, seq, request_id, call_id, tool, decision, grant_id, started_at)
VALUES (?, ?, 5, ?, 'call_2', 'edit', 'allowed', ?, 4)`, []any{unsettled, run, req, grant}},
	)
	closeStore(t, old)
	dump := columnDump(t, dir, "conversations", "runs", "messages", "grants", "workspace_changes")
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) {
		t.Fatalf("version = %d, want %d", v, len(migrations))
	}
	if after := dump(); after != before {
		t.Fatalf("migration changed data:\nbefore %s\nafter  %s", before, after)
	}
	rec := inspect(t, s, run)
	if rec.Format != 1 || rec.Retained || rec.ClientRequest != "" || rec.FollowsRunID != "" || rec.SideOf != "" || rec.CancelAccepted ||
		kinds(rec.Entries) != "ROCO" || !rec.Tools || rec.LegacyGrant == nil || rec.LegacyGrant.Granter != "bob" ||
		rec.LegacyGrant.Mode != "allow_write" || rec.Entries[1].Operation.LegacyGrantID != grant {
		t.Fatalf("migrated run = %+v", rec)
	}
	// Operations recorded before replies existed still count.
	if got := states(rec.Calls); got != "0:call_1=confirmed 1:call_2=unknown" || rec.Calls[0].Path != "a.txt" {
		t.Fatalf("calls = %s (%+v)", got, rec.Calls)
	}
	recs, fails := recoverAll(t, s)
	if len(fails) != 0 || len(recs) != 1 || recs[0].Disposition != "interrupted" || recs[0].Confirmed != 1 || recs[0].Unknown != 1 {
		t.Fatalf("recovery = %+v, %+v", recs, fails)
	}
	p := begin(t, s, conv, "continue", textRun)
	if p.FollowsRunID != run || len(p.Prior) != 1 || p.Prior[0].Outcome != "interrupted" || p.Prior[0].Prompt != "v2 prompt" {
		t.Fatalf("continuation = %+v", p)
	}
}

func TestPairingGuardFollowsReplyPositionsAndLeavesRowsUnchanged(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := retain(t, s, "", "seed", agentRun)
	r1 := reply(t, p, 1, ReplyRecord{Text: "working", Calls: []ReplyCall{
		call(0, "call_a", "edit", `{"path":"a"}`), call(1, "call_b", "read", `{"path":"b"}`), call(2, "call_c", "write", `{not json`),
	}})
	// Written out of order, with a duplicate for call_a and an orphan.
	c := intent(t, p, r1, "call_c", "write", "allowed", 2)
	settle(t, p, c, Settlement{Outcome: "ok", Effect: "confirmed", Change: &Change{Path: "c.txt", Created: true, After: digest("c", 1)}, Result: &Result{Content: "C"}})
	a := intent(t, p, r1, "call_a", "edit", "allowed", 0)
	dup := intent(t, p, r1, "call_a", "edit", "allowed", 0)
	settle(t, p, dup, ok("A-duplicate"))
	settle(t, p, a, ok("A"))
	orphan := intent(t, p, r1, "call_z", "read", "allowed", 9)
	settle(t, p, orphan, ok("orphan"))
	// A later reply reuses call_a; it pairs within its own reply.
	// Two calls of one reply that share an ID each take their own operation.
	r2 := reply(t, p, 2, ReplyRecord{Text: "again", Calls: []ReplyCall{
		call(0, "call_a", "read", `{}`), call(1, "twin", "read", `{}`), call(2, "twin", "read", `{}`),
	}})
	a2 := intent(t, p, r2, "call_a", "read", "allowed", 0)
	settle(t, p, a2, Settlement{Outcome: "error", Effect: "none", Result: &Result{Content: "no such file", IsError: true}})
	t1 := intent(t, p, r2, "twin", "read", "allowed", 1)
	settle(t, p, t1, ok("T1"))
	t2 := intent(t, p, r2, "twin", "read", "allowed", 2)
	reply(t, p, 3, ReplyRecord{Text: "done"})
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
	tables := []string{"model_requests", "operations", "workspace_changes", "reply_calls", "context_replies", "context_results", "recoveries"}
	before := dumpTables(t, dir, tables...)
	closeStore(t, s)

	s = open(t, dir)
	shown, err := s.Show(ctx, "/ws", p.ID)
	must(t, err)
	inspect(t, s, p.RunID)
	next := begin(t, s, p.ID, "next", textRun)
	for _, got := range [][]Turn{shown, next.Prior} {
		if len(got) != 1 || !got[0].Retained || got[0].RunID != p.RunID || len(got[0].Replies) != 3 {
			t.Fatalf("turns = %+v", got)
		}
		first := got[0].Replies[0]
		if first.RequestID != r1 || first.Text != "working" || first.Aborted ||
			states(first.Calls) != "0:call_a=confirmed 1:call_b=not_started 2:call_c=confirmed" {
			t.Fatalf("first reply = %+v", first)
		}
		ca, cb, cc := first.Calls[0], first.Calls[1], first.Calls[2]
		if ca.OperationID != a || ca.Result == nil || ca.Result.Content != "A" || ca.Name != "edit" || string(ca.Arguments) != `{"path":"a"}` {
			t.Errorf("call_a = %+v", ca)
		}
		if cb.OperationID != "" || cb.Result != nil || string(cb.Arguments) != `{"path":"b"}` {
			t.Errorf("call_b = %+v", cb)
		}
		if cc.OperationID != c || cc.Path != "c.txt" || cc.Effect != "confirmed" || cc.Result.Content != "C" || string(cc.Arguments) != `{not json` {
			t.Errorf("call_c = %+v", cc)
		}
		second := got[0].Replies[1].Calls
		if states(second) != "0:call_a=confirmed 1:twin=confirmed 2:twin=unknown" || second[0].OperationID != a2 ||
			*second[0].Result != (Result{Content: "no such file", IsError: true}) || second[1].OperationID != t1 || second[2].OperationID != t2 {
			t.Errorf("second reply calls = %+v", second)
		}
		if last := got[0].Replies[2]; last.Text != "done" || len(last.Calls) != 0 {
			t.Errorf("last reply = %+v", last)
		}
	}
	if after := dumpTables(t, dir, tables...); after != before {
		t.Fatalf("reading changed stored rows:\nbefore %s\nafter  %s", before, after)
	}
}

func TestRetentionKeepsPayloadsOnlyInContextTables(t *testing.T) {
	const text, name, args, result = "REPLY-SENTINEL-1a", "NAME-SENTINEL-2b", "ARGS-SENTINEL-3c", "RESULT-SENTINEL-4d"
	sentinels := []string{text, name, args, result}
	record := func(t *testing.T, dir string, keep bool) {
		t.Helper()
		ctx := context.Background()
		s := open(t, dir)
		p, err := s.Begin(ctx, bind("/ws"), "", "prompt", Options{Tools: agentRun, Retain: keep, ClientRequest: randomID()})
		must(t, err)
		defer closePending(t, p)
		req := reply(t, p, 1, ReplyRecord{Text: text, Calls: []ReplyCall{
			{Position: 0, CallID: "call_1", Tool: "unknown", Name: name, Arguments: json.RawMessage(`{"q":"` + args + `"}`)},
			call(1, "call_2", "read", `{"path":"`+args+`"}`),
		}})
		op := intent(t, p, req, "call_2", "read", "allowed", 1)
		settle(t, p, op, ok(result))
		cut := randomID()
		must(t, p.BeginRequest(ctx, cut, 2))
		must(t, p.FinishRequest(ctx, cut, RequestResult{Outcome: "cancelled", Upstream: "unknown", Reply: &ReplyRecord{Text: text, Aborted: true}}))
		must(t, p.Finish(ctx, "answer", "cancelled"))
	}
	scanFiles := func(t *testing.T, dir string) []string {
		t.Helper()
		var found []string
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
			for _, sen := range sentinels {
				if bytes.Contains(b, []byte(sen)) {
					found = append(found, filepath.Base(path)+":"+sen)
				}
			}
			return err
		})
		must(t, err)
		return found
	}

	t.Run("not retained", func(t *testing.T) {
		dir := t.TempDir()
		record(t, dir, false)
		// The store is still open here, so the WAL holds recent pages.
		if found := scanFiles(t, dir); len(found) != 0 {
			t.Fatalf("payloads stored without retention: %v", found)
		}
		s := open(t, dir)
		turns := show(t, s, "/ws", list(t, s, "/ws")[0].ID)
		r := turns[0].Replies
		if turns[0].Retained || len(r) != 2 || r[0].Text != "" || r[0].Calls[0].Name != "" || r[0].Calls[0].Arguments != nil ||
			r[0].Calls[0].Tool != "unknown" || r[0].Calls[1].Result != nil || !r[1].Aborted {
			t.Fatalf("turn = %+v", turns[0])
		}
		closeStore(t, s)
		if found := scanFiles(t, dir); len(found) != 0 {
			t.Fatalf("payloads stored without retention: %v", found)
		}
	})
	t.Run("retained", func(t *testing.T) {
		dir := t.TempDir()
		record(t, dir, true)
		db := rawDB(t, dir)
		for _, table := range tableNames(t, db) {
			dump := dumpTable(t, db, table)
			for _, sen := range sentinels {
				in := strings.Contains(dump, sen)
				want := table == "context_replies" && sen != result || table == "context_results" && sen == result
				if in != want {
					t.Errorf("table %s holds %s: %v, want %v", table, sen, in, want)
				}
			}
		}
	})
}

// deadRun records a run with every derived call state and abandons it.
func deadRun(t *testing.T, s *Store, cancel bool) (*Pending, string) {
	t.Helper()
	ctx := context.Background()
	p := begin(t, s, "", "work", agentRun)
	req := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{
		call(0, "read", "read", `{}`), call(1, "edit", "edit", `{}`), call(2, "open", "write", `{}`),
		call(3, "maybe", "write", `{}`), call(4, "never", "write", `{}`), call(5, "held", "write", `{}`), call(6, "bad", "read", `{}`),
	}})
	settle(t, p, intent(t, p, req, "read", "read", "allowed", 0), Settlement{Outcome: "ok", Effect: "none"})
	settle(t, p, intent(t, p, req, "edit", "edit", "allowed", 1), *edit("a.txt", nil, digest("a", 1)))
	intent(t, p, req, "open", "write", "allowed", 2)
	settle(t, p, intent(t, p, req, "maybe", "write", "allowed", 3), Settlement{Outcome: "cancelled", Effect: "unknown"})
	settle(t, p, intent(t, p, req, "held", "write", "allowed", 5), Settlement{Outcome: "cancelled", Effect: "none"})
	settle(t, p, intent(t, p, req, "bad", "read", "rejected", 6), Settlement{Outcome: "rejected", Effect: "none"})
	if cancel {
		must(t, p.Cancel(ctx))
	}
	abandon(t, p)
	return p, "0:read=confirmed 1:edit=confirmed 2:open=unknown 3:maybe=unknown 4:never=not_started 5:held=not_started 6:bad=refused"
}

func TestRecoveryDerivesStatesAndDisposition(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel accepted %v", stopped), func(t *testing.T) {
			dir := t.TempDir()
			s := open(t, dir)
			p, want := deadRun(t, s, stopped)
			disposition := map[bool]string{false: "interrupted", true: "stopped"}[stopped]

			// Inspection reports but never decides.
			rec := inspect(t, s, p.RunID)
			if rec.Live || rec.Recovery != nil || rec.CancelAccepted != stopped || states(rec.Calls) != want {
				t.Fatalf("before recovery = %+v", rec)
			}
			if n := dumpTable(t, rawDB(t, dir), "recoveries"); n != "" {
				t.Fatalf("Inspect recorded a recovery: %s", n)
			}

			other := open(t, dir)
			recs, fails := recoverAll(t, other)
			if len(fails) != 0 || len(recs) != 1 {
				t.Fatalf("recover = %+v, %+v", recs, fails)
			}
			r := recs[0]
			if r.RunID != p.RunID || r.ConversationID != p.ID || r.Disposition != disposition ||
				r.Confirmed != 2 || r.Unknown != 2 || r.NotStarted != 2 || states(r.Calls) != "2:open=unknown 3:maybe=unknown 4:never=not_started 5:held=not_started" {
				t.Fatalf("recovery = %+v", r)
			}
			rec = inspect(t, other, p.RunID)
			if rec.Recovery == nil || fmt.Sprint(*rec.Recovery) != fmt.Sprint(r) || rec.Outcome != "" || rec.Live {
				t.Fatalf("after recovery = %+v", rec)
			}
			if got := show(t, other, "/ws", p.ID); got[0].Outcome != disposition {
				t.Fatalf("turn outcome = %q", got[0].Outcome)
			}
			if got := list(t, other, "/ws"); got[0].State != disposition {
				t.Fatalf("list state = %q", got[0].State)
			}
		})
	}
}

func TestRecoverLeavesLiveRunsAloneAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	owner := open(t, dir)
	p := begin(t, owner, "", "long test", textRun)
	must(t, p.BeginRequest(ctx, randomID(), 1))

	other := open(t, dir) // stands in for a second invocation
	if recs, fails := recoverAll(t, other); len(recs) != 0 || len(fails) != 0 {
		t.Fatalf("recovered a live run: %+v %+v", recs, fails)
	}
	if rec := inspect(t, other, p.RunID); !rec.Live || rec.Recovery != nil || rec.State != "running" {
		t.Fatalf("live run = %+v", rec)
	}
	// The owner keeps writing after the sweep.
	must(t, p.BeginRequest(ctx, randomID(), 2))
	abandon(t, p)

	recs, _ := recoverAll(t, other)
	if len(recs) != 1 || recs[0].Disposition != "interrupted" {
		t.Fatalf("recover = %+v", recs)
	}
	want := render(inspect(t, other, p.RunID))
	snapshot := dumpAll(t, dir)
	for range 2 {
		s := open(t, dir)
		if recs, fails := recoverAll(t, s); len(recs) != 0 || len(fails) != 0 {
			t.Fatalf("second sweep = %+v %+v", recs, fails)
		}
		if got := render(inspect(t, s, p.RunID)); got != want {
			t.Fatalf("reopen changed the record:\n%s\n%s", got, want)
		}
		closeStore(t, s)
	}
	if after := dumpAll(t, dir); after != snapshot {
		t.Fatal("reopening changed the store")
	}
}

func TestRecoveryKilledMidSweepCompletesOnReopen(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	a, wantA := deadRun(t, s, false)
	b, wantB := deadRun(t, s, true)
	closeStore(t, s)
	facts := []string{"work_runs", "model_requests", "reply_calls", "operations", "workspace_changes"}
	before := dumpTables(t, dir, facts...)

	// A real process dies inside the second recovery transaction.
	_, err := runHelper(t, "recover-killed", dir, "2")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatalf("child was not killed by a signal: %v", err)
	}

	// Only the committed decision survives; inspection records nothing.
	s = open(t, dir)
	var decided, undecided string
	for _, run := range []string{a.RunID, b.RunID} {
		if inspect(t, s, run).Recovery != nil {
			decided = run
		} else {
			undecided = run
		}
	}
	if decided == "" || undecided == "" {
		t.Fatalf("after the kill, decided %q, undecided %q; want one of each", decided, undecided)
	}

	recs, fails := recoverAll(t, s)
	if len(fails) != 0 || len(recs) != 1 || recs[0].RunID != undecided {
		t.Fatalf("resumed sweep = %+v, %+v; want only %s", recs, fails, undecided)
	}
	for run, want := range map[string]string{a.RunID: "interrupted " + wantA, b.RunID: "stopped " + wantB} {
		rec := inspect(t, s, run)
		if rec.Recovery == nil || rec.Recovery.Disposition+" "+states(rec.Calls) != want || rec.Recovery.Unknown != 2 {
			t.Errorf("run %s = %+v", run, rec.Recovery)
		}
	}
	closeStore(t, s)

	// Reopening again decides nothing new, and no fact was rewritten.
	snapshot := dumpAll(t, dir)
	s = open(t, dir)
	if recs, fails := recoverAll(t, s); len(recs) != 0 || len(fails) != 0 {
		t.Fatalf("third sweep = %+v %+v", recs, fails)
	}
	if dumpAll(t, dir) != snapshot {
		t.Fatal("reopening changed the store")
	}
	if after := dumpTables(t, dir, facts...); after != before {
		t.Fatalf("recovery rewrote run facts:\n%s\nwant:\n%s", after, before)
	}
}

func TestRunsThatFailClosedFailAloneWithAReason(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	good, _ := deadRun(t, s, false)
	newer, _ := deadRun(t, s, false)
	garbled := retain(t, s, "", "retained", textRun)
	reply(t, garbled, 1, ReplyRecord{Text: "t", Calls: []ReplyCall{call(0, "c", "read", `{}`)}})
	abandon(t, garbled)
	aborted := begin(t, s, "", "aborted", textRun)
	cut := reply(t, aborted, 1, ReplyRecord{Text: "partial", Aborted: true})
	abandon(t, aborted)
	closeStore(t, s)
	execAll(t, rawDB(t, dir),
		stmt{"UPDATE work_runs SET format = 2 WHERE run_id = ?", []any{newer.RunID}},
		stmt{`UPDATE context_replies SET calls = '[{"position":' WHERE run_id = ?`, []any{garbled.RunID}},
		stmt{"INSERT INTO reply_calls VALUES (?, ?, 0, 'c', 'read')", []any{cut, aborted.RunID}},
	)

	s = open(t, dir)
	recs, fails := recoverAll(t, s)
	if len(recs) != 1 || recs[0].RunID != good.RunID {
		t.Fatalf("recovered = %+v", recs)
	}
	reasons := map[string]string{}
	for _, f := range fails {
		reasons[f.RunID] = f.Reason
	}
	wantReason := map[*Pending]string{newer: "format 2", garbled: "cannot be decoded", aborted: "aborted reply has calls"}
	if len(reasons) != len(wantReason) {
		t.Fatalf("failures = %+v", fails)
	}
	for p, want := range wantReason {
		if !strings.Contains(reasons[p.RunID], want) {
			t.Errorf("run %s reason = %q, want %q", p.RunID, reasons[p.RunID], want)
		}
		var re *RunError
		if _, err := s.Inspect(ctx, p.RunID); !errors.As(err, &re) || re.RunID != p.RunID {
			t.Errorf("Inspect err = %v", err)
		}
		if _, err := s.Show(ctx, "/ws", p.ID); !errors.As(err, &re) || re.RunID != p.RunID {
			t.Errorf("Show err = %v", err)
		}
		before := dumpAll(t, dir)
		if _, err := s.Begin(ctx, bind("/ws"), p.ID, "continue", opts(textRun)); !errors.As(err, &re) || re.RunID != p.RunID {
			t.Errorf("Begin err = %v", err)
		}
		if after := dumpAll(t, dir); after != before {
			t.Errorf("refused continuation changed the store")
		}
		if msg := reasons[p.RunID]; strings.Contains(msg, "partial") || strings.Contains(msg, "position") {
			t.Errorf("reason leaks content: %q", msg)
		}
	}
	if s.Failed() {
		t.Fatal("a fail-closed run failed the store")
	}
	begin(t, s, good.ID, "continue", textRun)
}

func TestBeginRecoversDeadRunsAndChecksBeforeAccepting(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	first := turn(t, s, bind("/ws"), "", "first", "one", "completed")
	dead, _ := deadRun(t, s, false)
	p := begin(t, s, first.ID, "second", textRun)
	abandon(t, p)

	before := dumpAll(t, dir)
	tooBig := errors.New("context too large")
	var seen []Turn
	_, err := s.Begin(ctx, bind("/ws"), first.ID, "third", Options{ClientRequest: randomID(), Check: func(prior []Turn, _ string) error {
		seen = prior
		return tooBig
	}})
	if !errors.Is(err, tooBig) {
		t.Fatalf("err = %v, want the Check error", err)
	}
	if brief(seen) != brief([]Turn{{Prompt: "first", Answer: "one", Outcome: "completed"}, {Prompt: "second", Outcome: "interrupted"}}) {
		t.Fatalf("Check saw %s", brief(seen))
	}
	if after := dumpAll(t, dir); after != before || s.Failed() {
		t.Fatal("refused acceptance changed the store")
	}

	next, err := s.Begin(ctx, bind("/ws"), first.ID, "third", Options{ClientRequest: randomID(), Check: func([]Turn, string) error { return nil }})
	must(t, err)
	defer closePending(t, next)
	if len(next.Recovered) != 1 || next.Recovered[0].RunID != p.RunID || next.FollowsRunID != p.RunID ||
		len(next.Prior) != 2 || next.Prior[1].Outcome != "interrupted" {
		t.Fatalf("pending = %+v", next)
	}
	if rec := inspect(t, s, next.RunID); rec.FollowsRunID != p.RunID || rec.Live != true {
		t.Fatalf("new run = %+v", rec)
	}
	// The other conversation's dead run is left to Recover.
	if rec := inspect(t, s, dead.RunID); rec.Recovery != nil {
		t.Fatalf("Begin recovered another conversation: %+v", rec.Recovery)
	}
}

func TestResentRequestIDCreatesNoRun(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	o := opts(textRun)
	p, err := s.Begin(ctx, bind("/ws"), "", "hello", o)
	must(t, err)

	// While the original is live, a resend still reports it.
	var dup *DuplicateError
	if _, err = s.Begin(ctx, bind("/ws"), "", "hello", o); !errors.As(err, &dup) ||
		*dup != (DuplicateError{RunID: p.RunID, ConversationID: p.ID, Outcome: OutcomeUnfinished}) {
		t.Fatalf("live resend err = %v", err)
	}
	must(t, p.Finish(ctx, "hi", "completed"))
	closePending(t, p)
	before := dumpAll(t, dir)
	if _, err = s.Begin(ctx, bind("/ws"), "", "hello", o); !errors.As(err, &dup) || dup.Outcome != "completed" {
		t.Fatalf("resend err = %v", err)
	}
	for name, target := range map[string]struct {
		b          Binding
		id, prompt string
	}{
		"other prompt":    {bind("/ws"), "", "bye"},
		"other workspace": {bind("/elsewhere"), "", "hello"},
		"as continuation": {bind("/ws"), p.ID, "hello"},
	} {
		if _, err = s.Begin(ctx, target.b, target.id, target.prompt, o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if after := dumpAll(t, dir); after != before {
		t.Fatal("a resend changed the store")
	}

	// A continuation's ID dedupes against that conversation.
	c := opts(textRun)
	next, err := s.Begin(ctx, bind("/ws"), p.ID, "more", c)
	must(t, err)
	abandon(t, next)
	if _, err := s.Begin(ctx, bind("/ws"), p.ID[:8], "more", c); !errors.As(err, &dup) || dup.RunID != next.RunID {
		t.Fatalf("continuation resend err = %v", err)
	}
	if rec := inspect(t, s, next.RunID); rec.ClientRequest != c.ClientRequest {
		t.Fatalf("client request = %q", rec.ClientRequest)
	}
	if _, err := s.Begin(ctx, bind("/ws"), "", "x", Options{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing request ID err = %v", err)
	}
}

// Duplicate gives the refusal Begin would give a resent request, while its
// run lives and after, and changes nothing; an unused ID is no refusal.
func TestDuplicateReportsAcceptedRequestWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	o := opts(agentRun)
	p, err := s.Begin(ctx, bind("/ws"), "", "hello", o)
	must(t, err)

	before := dumpAll(t, dir)
	var dup *DuplicateError
	if err := s.Duplicate(ctx, bind("/ws"), "", "hello", o); !errors.As(err, &dup) ||
		*dup != (DuplicateError{RunID: p.RunID, ConversationID: p.ID, Outcome: OutcomeUnfinished}) {
		t.Fatalf("live duplicate err = %v", err)
	}
	if err := s.Duplicate(ctx, bind("/ws"), "", "bye", o); !errors.Is(err, ErrInvalid) {
		t.Errorf("other input err = %v, want ErrInvalid", err)
	}
	for name, other := range map[string]Options{"unused": opts(agentRun), "blank": {Tools: agentRun}} {
		if err := s.Duplicate(ctx, bind("/ws"), "", "hello", other); err != nil {
			t.Errorf("%s request ID err = %v, want nil", name, err)
		}
	}
	if after := dumpAll(t, dir); after != before {
		t.Fatal("Duplicate changed the store")
	}

	must(t, p.Finish(ctx, "hi", "completed"))
	closePending(t, p)
	if err := s.Duplicate(ctx, bind("/ws"), "", "hello", o); !errors.As(err, &dup) || dup.RunID != p.RunID || dup.Outcome != "completed" {
		t.Fatalf("finished duplicate err = %v", err)
	}
}

func TestFailedWriteFailsTheStoreForLaterWrites(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := begin(t, s, "", "q", agentRun)
	req := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{call(0, "e", "edit", `{}`), call(1, "f", "edit", `{}`)}})
	op := intent(t, p, req, "e", "edit", "allowed", 0)
	faults := 0
	s.fault = func(op string) error {
		faults++
		if op == "record operation result" {
			return errors.New("disk full")
		}
		return nil
	}
	err := p.FinishOperation(ctx, op, *edit("a.txt", nil, digest("a", 1)))
	if !errors.Is(err, ErrStorage) || !s.Failed() {
		t.Fatalf("err = %v, failed = %v", err, s.Failed())
	}
	before := dumpAll(t, dir)
	faults = 0
	_, _, recoverErr := s.Recover(ctx)
	_, beginErr := s.Begin(ctx, bind("/ws"), "", "another", opts(textRun))
	for name, err := range map[string]error{
		"Finish":          p.Finish(ctx, "", "failed"),
		"Cancel":          p.Cancel(ctx),
		"BeginRequest":    p.BeginRequest(ctx, randomID(), 2),
		"FinishRequest":   p.FinishRequest(ctx, req, RequestResult{Outcome: "completed", Upstream: "reported"}),
		"BeginOperation":  p.BeginOperation(ctx, Intent{ID: randomID(), RequestID: req, CallID: "f", Tool: "edit", Decision: "allowed", Position: 1}),
		"FinishOperation": p.FinishOperation(ctx, op, Settlement{Outcome: "ok", Effect: "none"}),
		"Recover":         recoverErr,
		"Begin":           beginErr,
	} {
		if !errors.Is(err, ErrStorage) {
			t.Errorf("%s after a failed write: err = %v, want ErrStorage", name, err)
		}
	}
	if after := dumpAll(t, dir); after != before || faults != 0 {
		t.Fatalf("a failed store wrote again (%d commits attempted)", faults)
	}
	abandon(t, p)

	s2 := open(t, dir)
	recs, _ := recoverAll(t, s2)
	if len(recs) != 1 || recs[0].Disposition != "interrupted" || states(recs[0].Calls) != "0:e=unknown 1:f=not_started" {
		t.Fatalf("recovery = %+v", recs)
	}
}

func TestFailedCancellationCommitFailsTheStore(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := begin(t, s, "", "q", textRun)
	s.fault = func(op string) error {
		if op == "record cancellation" {
			return errors.New("io error")
		}
		return nil
	}
	if err := p.Cancel(ctx); !errors.Is(err, ErrStorage) || !s.Failed() {
		t.Fatalf("err = %v", err)
	}
	if rec := inspect(t, s, p.RunID); rec.CancelAccepted || rec.State != "running" {
		t.Fatalf("run = %+v", rec)
	}
}

func TestCancelIsDurableIdempotentAndKeepsTerminalOutcomes(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := begin(t, s, "", "q", textRun)
	must(t, p.Cancel(ctx))
	must(t, p.Cancel(ctx))
	if rec := inspect(t, s, p.RunID); !rec.CancelAccepted || rec.State != "stopping" {
		t.Fatalf("after Cancel = %+v", rec)
	}
	must(t, p.Finish(ctx, "", "cancelled"))
	if err := p.Cancel(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Cancel after Finish err = %v", err)
	}
	if rec := inspect(t, s, p.RunID); rec.Outcome != "cancelled" || rec.State != "cancelled" {
		t.Fatalf("after Finish = %+v", rec)
	}

	// A terminal state written by another writer is never rewritten.
	q := begin(t, s, "", "q2", textRun)
	execAll(t, rawDB(t, dir),
		stmt{"UPDATE runs SET outcome = 'completed', finished_at = 1 WHERE id = ?", []any{q.RunID}},
		stmt{"UPDATE work_runs SET state = 'completed' WHERE run_id = ?", []any{q.RunID}},
	)
	must(t, q.Cancel(ctx))
	if rec := inspect(t, s, q.RunID); rec.CancelAccepted || rec.State != "completed" || rec.Outcome != "completed" {
		t.Fatalf("terminal run = %+v", rec)
	}
}

func TestRecordsRejectInconsistentReplies(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := begin(t, s, "", "q", textRun)
	n := 0
	for name, r := range map[string]ReplyRecord{
		"aborted with calls": {Aborted: true, Calls: []ReplyCall{call(0, "c", "read", `{}`)}},
		"repeated position":  {Calls: []ReplyCall{call(0, "a", "read", `{}`), call(0, "b", "read", `{}`)}},
		"negative position":  {Calls: []ReplyCall{call(-1, "a", "read", `{}`)}},
		"no tool":            {Calls: []ReplyCall{{CallID: "a"}}},
	} {
		id := randomID()
		n++
		must(t, p.BeginRequest(ctx, id, n))
		if err := p.FinishRequest(ctx, id, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &r}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	req := reply(t, p, 99, ReplyRecord{})
	if err := p.BeginOperation(ctx, Intent{ID: randomID(), RequestID: req, Tool: "read", Decision: "allowed", ArgsSHA256: "xyz"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad argument digest err = %v", err)
	}
	if s.Failed() {
		t.Fatal("rejected records failed the store")
	}
}

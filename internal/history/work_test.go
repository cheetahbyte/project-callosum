package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

func begin(t *testing.T, s *Store, id, prompt string, tools bool) *Pending {
	t.Helper()
	p, err := s.Begin(context.Background(), bind("/ws"), id, prompt, opts(tools))
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	t.Cleanup(func() { closePending(t, p) })
	return p
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func inspect(t *testing.T, s *Store, runID string) RunRecord {
	t.Helper()
	rec, err := s.Inspect(context.Background(), runID)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	return rec
}

func digest(c string, size int64) Digest {
	return Digest{SHA256: strings.Repeat(c, 64), Size: size}
}

func i64(v int64) *int64 { return &v }

// request records a finished model request and returns its ID.
func request(t *testing.T, p *Pending, number int, u Usage) string {
	t.Helper()
	ctx := context.Background()
	id := randomID()
	must(t, p.BeginRequest(ctx, id, number))
	must(t, p.FinishRequest(ctx, id, RequestResult{Outcome: "completed", Upstream: "reported", FinishReason: "tool_calls", Usage: u}))
	return id
}

// operation records an intent and, if st is not nil, its settlement.
func operation(t *testing.T, p *Pending, req, tool, decision string, before *Digest, st *Settlement) string {
	t.Helper()
	ctx := context.Background()
	id := randomID()
	must(t, p.BeginOperation(ctx, Intent{ID: id, RequestID: req, CallID: "call_" + id[:6], Tool: tool, Decision: decision, Before: before}))
	if st != nil {
		must(t, p.FinishOperation(ctx, id, *st))
	}
	return id
}

func edit(path string, before *Digest, after Digest) *Settlement {
	return &Settlement{Outcome: "ok", Effect: "confirmed", Change: &Change{Path: path, Created: before == nil, Before: before, After: after}}
}

// render formats a record with its entries' contents.
func render(rec RunRecord) string {
	entries, recovery := rec.Entries, rec.Recovery
	rec.Entries, rec.Recovery = nil, nil
	out := fmt.Sprintf("%+v", rec)
	if recovery != nil {
		out += fmt.Sprintf(" recovery:%+v", *recovery)
	}
	for _, e := range entries {
		switch {
		case e.Request != nil:
			out += fmt.Sprintf(" %d:%+v", e.Seq, *e.Request)
		case e.Operation != nil:
			out += fmt.Sprintf(" %d:%+v", e.Seq, *e.Operation)
		case e.Change != nil:
			out += fmt.Sprintf(" %d:%+v", e.Seq, *e.Change)
		}
	}
	return out
}

func kinds(entries []Entry) string {
	var b strings.Builder
	for _, e := range entries {
		switch {
		case e.Request != nil:
			b.WriteString("R")
		case e.Operation != nil:
			b.WriteString("O")
		case e.Change != nil:
			b.WriteString("C")
		}
	}
	return b.String()
}

func TestVersionOneStoreMigratesAndOldRunsHaveNoWorkHistory(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:1])
	must(t, err)
	conv := strings.Repeat("c", idLen)
	runA, runB := "abcd"+strings.Repeat("0", idLen-4), "abcd"+strings.Repeat("1", idLen-4)
	execAll(t, old.db, stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1)", []any{conv, bind("/ws").Endpoint}})
	for i, run := range []string{runA, runB} {
		must(t, old.q.InsertRun(ctx, sqldb.InsertRunParams{ID: run, ConversationID: conv, Seq: int64(i + 1), StartedAt: 1}))
		must(t, old.q.InsertMessage(ctx, sqldb.InsertMessageParams{ConversationID: conv, Seq: int64(i + 1), RunID: run, Role: "user", Content: "old", CreatedAt: 1}))
	}
	closeStore(t, old)

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) {
		t.Fatalf("version = %d, want %d", v, len(migrations))
	}
	if _, err := s.Inspect(ctx, runA); !errors.Is(err, ErrNoWorkHistory) {
		t.Fatalf("old run err = %v, want ErrNoWorkHistory", err)
	}
	if _, err := s.Inspect(ctx, "abcd"); !errors.Is(err, ErrRunAmbiguous) {
		t.Fatalf("shared prefix err = %v, want ErrRunAmbiguous", err)
	}
	for _, id := range []string{"abc", strings.Repeat("e", idLen), "zzzzzzzz", runA + "0"} {
		if _, err := s.Inspect(ctx, id); !errors.Is(err, ErrRunNotFound) {
			t.Errorf("Inspect(%q) err = %v, want ErrRunNotFound", id, err)
		}
	}
	p := begin(t, s, conv, "new", textRun)
	if len(p.Prior) != 2 || len(p.Unknown) != 0 {
		t.Fatalf("continuation of old conversation = %+v", p)
	}
	if rec := inspect(t, s, p.RunID); rec.InstructionSeq != 3 || rec.ConversationID != conv {
		t.Fatalf("new run = %+v", rec)
	}
}

func TestWorkHistoryRoundTripAfterReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := begin(t, s, "", "fix the test", agentRun)
	if !p.Tools || len(p.Unknown) != 0 {
		t.Fatalf("pending = %+v", p)
	}
	d0, d1, d2 := digest("0", 10), digest("1", 11), digest("2", 12)
	r1 := request(t, p, 1, Usage{Input: i64(10), Output: i64(0), CacheWrite: i64(3)})
	read := operation(t, p, r1, "read", "allowed", nil, &Settlement{Outcome: "ok", Effect: "none"})
	ed := operation(t, p, r1, "edit", "allowed", &d0, edit("src/a.go", &d0, d1))
	code := 1
	sh := operation(t, p, r1, "shell", "allowed", nil, &Settlement{Outcome: "ok", Effect: "untracked", ShellStatus: "exited", ExitCode: &code})
	r2 := request(t, p, 2, Usage{})
	rejected := operation(t, p, r2, "launch", "rejected", nil, &Settlement{Outcome: "rejected", Effect: "none"})
	request(t, p, 3, Usage{Input: i64(5), Output: i64(7), CacheRead: i64(0), CacheWrite: i64(0)})
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
	// A later turn creates another file and replaces src/a.go again.
	p2 := begin(t, s, p.ID, "again", agentRun)
	r := request(t, p2, 1, Usage{})
	operation(t, p2, r, "write", "allowed", nil, edit("new.txt", nil, d2))
	operation(t, p2, r, "write", "allowed", nil, edit("src/a.go", &d1, d2))
	must(t, p2.Finish(ctx, "", "completed"))
	closeStore(t, s)

	s = open(t, dir)
	rec := inspect(t, s, p.RunID[:8])
	if rec.RunID != p.RunID || rec.ConversationID != p.ID || rec.InstructionSeq != 1 || rec.Initiator != "user" ||
		!isID(rec.AgentID) || !isID(rec.InstanceID) || rec.Computer != "local" || rec.Workspace != "/ws" ||
		rec.Provider != "soma" || rec.Endpoint != bind("/ws").Endpoint || rec.Upstream != "openai" || rec.Model != "m1" ||
		rec.State != "completed" || rec.Outcome != "completed" || rec.FinishedAt.Before(rec.StartedAt) {
		t.Fatalf("run = %+v", rec)
	}
	if !rec.Tools || rec.LegacyGrant != nil {
		t.Fatalf("run kind: tools %v, legacy grant %+v; want an agent run without a legacy grant", rec.Tools, rec.LegacyGrant)
	}
	if got := kinds(rec.Entries); got != "ROOCOROR" {
		t.Fatalf("entry kinds = %s", got)
	}
	for i := 1; i < len(rec.Entries); i++ {
		if rec.Entries[i].Seq <= rec.Entries[i-1].Seq {
			t.Fatalf("entries out of order: %+v", rec.Entries)
		}
	}
	u1, u2, u3 := rec.Entries[0].Request.Usage, rec.Entries[5].Request.Usage, rec.Entries[7].Request.Usage
	if *u1.Input != 10 || *u1.Output != 0 || u1.CacheRead != nil || *u1.CacheWrite != 3 {
		t.Errorf("usage 1 = %+v", u1)
	}
	if u2 != (Usage{}) || *u3.CacheRead != 0 || *u3.CacheWrite != 0 || *u3.Output != 7 {
		t.Errorf("usage 2 = %+v, usage 3 = %+v", u2, u3)
	}
	if q := rec.Entries[0].Request; q.ID != r1 || q.Number != 1 || q.Outcome != "completed" || q.Upstream != "reported" || q.FinishReason != "tool_calls" || q.FinishedAt.IsZero() {
		t.Errorf("request 1 = %+v", q)
	}
	wantOps := []struct {
		entry                               int
		id, tool, decision, outcome, effect string
	}{
		{1, read, "read", "allowed", "ok", "none"},
		{2, ed, "edit", "allowed", "ok", "confirmed"},
		{4, sh, "shell", "allowed", "ok", "untracked"},
		{6, rejected, "launch", "rejected", "rejected", "none"},
	}
	for _, w := range wantOps {
		o := rec.Entries[w.entry].Operation
		if o == nil || o.ID != w.id || o.Tool != w.tool || o.Decision != w.decision || o.Outcome != w.outcome ||
			o.Effect != w.effect || o.LegacyGrantID != "" || o.CallID != "call_"+w.id[:6] || o.SettledAt.IsZero() {
			t.Errorf("operation %d = %+v", w.entry, o)
		}
	}
	if o := rec.Entries[2].Operation; o.RequestID != r1 || o.Before == nil || *o.Before != d0 {
		t.Errorf("edit = %+v", o)
	}
	if o := rec.Entries[4].Operation; o.ShellStatus != "exited" || o.ExitCode == nil || *o.ExitCode != 1 {
		t.Errorf("shell = %+v", o)
	}
	if o := rec.Entries[6].Operation; o.RequestID != r2 {
		t.Errorf("rejected = %+v", o)
	}
	c := rec.Entries[3].Change
	if c == nil || c.OperationID != ed || c.Path != "src/a.go" || c.Created || *c.Before != d0 || c.After != d1 {
		t.Fatalf("change = %+v", c)
	}

	changes, err := s.Changes(ctx, "/ws", "src/a.go")
	must(t, err)
	if len(changes) != 2 || changes[0].RunID != p.RunID || changes[0].OperationID != ed || changes[0].After != d1 ||
		changes[0].InstructionSeq != 1 || changes[0].ConversationID != p.ID || changes[0].Created || changes[0].At.IsZero() ||
		changes[1].RunID != p2.RunID || changes[1].InstructionSeq != 3 || changes[1].After != d2 {
		t.Fatalf("changes = %+v", changes)
	}
	if created, err := s.Changes(ctx, "/ws", "new.txt"); err != nil || len(created) != 1 || !created[0].Created {
		t.Fatalf("created changes = %+v, %v", created, err)
	}
	if other, err := s.Changes(ctx, "/elsewhere", "src/a.go"); err != nil || len(other) != 0 {
		t.Fatalf("other workspace = %+v, %v", other, err)
	}
	if _, err := s.Changes(ctx, "/ws", "../a.go"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("escaping path err = %v", err)
	}
}

func TestUnsettledOperationReadsUnknownAfterReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := begin(t, s, "", "q", agentRun)
	d0, d1 := digest("a", 1), digest("b", 2)
	r := request(t, p, 1, Usage{})
	operation(t, p, r, "edit", "allowed", &d0, edit("a.txt", &d0, d1))
	pending := operation(t, p, r, "edit", "allowed", &d1, nil)
	cancelled := operation(t, p, r, "write", "allowed", nil, &Settlement{Outcome: "cancelled", Effect: "unknown"})
	r2 := randomID()
	must(t, p.BeginRequest(ctx, r2, 2))
	must(t, p.Cancel(ctx))
	must(t, p.Cancel(ctx))
	// The process ends here: no settlement and no Finish.
	closePending(t, p)
	closeStore(t, s)

	s = open(t, dir)
	rec := inspect(t, s, p.RunID)
	if rec.Outcome != "" || rec.State != "stopping" || !rec.FinishedAt.IsZero() || kinds(rec.Entries) != "ROCOOR" {
		t.Fatalf("run = %+v", rec)
	}
	if c := rec.Entries[2].Change; c.After != d1 {
		t.Fatalf("earlier confirmation lost: %+v", c)
	}
	if o := rec.Entries[3].Operation; o.ID != pending || o.Effect != "unknown" || o.Outcome != "" || !o.SettledAt.IsZero() {
		t.Fatalf("unsettled operation = %+v", o)
	}
	if q := rec.Entries[5].Request; q.ID != r2 || q.Outcome != "" || q.Upstream != "unknown" || !q.FinishedAt.IsZero() {
		t.Fatalf("unfinished request = %+v", q)
	}

	next := begin(t, s, p.ID, "continue", textRun)
	want := []UnknownOperation{{p.RunID, pending, "edit"}, {p.RunID, cancelled, "write"}}
	if fmt.Sprint(next.Unknown) != fmt.Sprint(want) {
		t.Fatalf("unknown = %+v, want %+v", next.Unknown, want)
	}
}

func TestTerminalOutcomeIsNeverRewritten(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := begin(t, s, "", "q", textRun)
	must(t, p.Cancel(ctx))
	must(t, p.Finish(ctx, "", "cancelled"))
	for name, err := range map[string]error{
		"Finish":       p.Finish(ctx, "late", "completed"),
		"Stopping":     p.Cancel(ctx),
		"BeginRequest": p.BeginRequest(ctx, randomID(), 1),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s after Finish err = %v, want ErrInvalid", name, err)
		}
	}
	if rec := inspect(t, s, p.RunID); rec.Outcome != "cancelled" || rec.State != "cancelled" {
		t.Fatalf("run = %+v", rec)
	}

	// Another writer stored a terminal outcome first: Finish changes nothing.
	q := begin(t, s, "", "q2", textRun)
	_, err := rawDB(t, s.root.Name()).ExecContext(ctx, "UPDATE runs SET outcome = 'failed', finished_at = 1 WHERE id = ?", q.RunID)
	must(t, err)
	if err := q.Finish(ctx, "answer", "completed"); !errors.Is(err, ErrStorage) {
		t.Fatalf("Finish over stored outcome err = %v", err)
	}
	if rec := inspect(t, s, q.RunID); rec.Outcome != "failed" || rec.State != "running" {
		t.Fatalf("run = %+v", rec)
	}
	if turns := show(t, s, "/ws", q.ID); turns[0].Answer != "" {
		t.Fatalf("answer recorded: %+v", turns)
	}

	closePending(t, q)
	if err := q.Cancel(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Stopping after Close err = %v", err)
	}
}

func TestInvalidRecordsWriteNothing(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	other := begin(t, s, "", "other", textRun)
	foreign := request(t, other, 1, Usage{})
	p := begin(t, s, "", "q", agentRun)
	d := digest("d", 4)
	req := request(t, p, 1, Usage{})
	allowed := operation(t, p, req, "edit", "allowed", nil, nil)
	rejected := operation(t, p, req, "nope", "rejected", nil, nil)
	settled := operation(t, p, req, "read", "allowed", nil, &Settlement{Outcome: "ok", Effect: "none"})
	before := render(inspect(t, s, p.RunID))

	change := func(path string, created bool, b *Digest, a Digest) *Change {
		return &Change{Path: path, Created: created, Before: b, After: a}
	}
	settlements := map[string]struct {
		op string
		st Settlement
	}{
		"confirmed without change": {allowed, Settlement{Outcome: "ok", Effect: "confirmed"}},
		"change without confirmed": {allowed, Settlement{Outcome: "ok", Effect: "none", Change: change("a", true, nil, d)}},
		"created with before":      {allowed, Settlement{Outcome: "ok", Effect: "confirmed", Change: change("a", true, &d, d)}},
		"replaced without before":  {allowed, Settlement{Outcome: "ok", Effect: "confirmed", Change: change("a", false, nil, d)}},
		"parent path":              {allowed, *edit("../a", nil, d)},
		"absolute path":            {allowed, *edit("/a", nil, d)},
		"dot path":                 {allowed, *edit(".", nil, d)},
		"unclean path":             {allowed, *edit("a//b", nil, d)},
		"uppercase digest":         {allowed, *edit("a", nil, Digest{SHA256: strings.Repeat("D", 64)})},
		"short digest":             {allowed, *edit("a", nil, Digest{SHA256: "abc"})},
		"negative size":            {allowed, *edit("a", nil, digest("d", -1))},
		"unknown effect":           {allowed, Settlement{Outcome: "ok", Effect: "maybe"}},
		"unknown outcome":          {allowed, Settlement{Outcome: "fine", Effect: "none"}},
		"allowed settles denied":   {allowed, Settlement{Outcome: "denied", Effect: "none"}},
		"rejected settles ok":      {rejected, Settlement{Outcome: "ok", Effect: "none"}},
		"rejected with effect":     {rejected, Settlement{Outcome: "rejected", Effect: "unknown"}},
		"rejected settles denied":  {rejected, Settlement{Outcome: "denied", Effect: "none"}},
		"already settled":          {settled, Settlement{Outcome: "ok", Effect: "none"}},
		"unknown operation":        {randomID(), Settlement{Outcome: "ok", Effect: "none"}},
		"control in shell status":  {allowed, Settlement{Outcome: "ok", Effect: "untracked", ShellStatus: "a\nb"}},
	}
	for name, c := range settlements {
		if err := p.FinishOperation(ctx, c.op, c.st); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	intents := map[string]Intent{
		"foreign request":  {ID: randomID(), RequestID: foreign, Tool: "read", Decision: "allowed"},
		"long call ID":     {ID: randomID(), RequestID: req, CallID: strings.Repeat("x", maxLabel+1), Tool: "read", Decision: "allowed"},
		"control call ID":  {ID: randomID(), RequestID: req, CallID: "a\x00", Tool: "read", Decision: "allowed"},
		"unknown decision": {ID: randomID(), RequestID: req, Tool: "read", Decision: "maybe"},
		"denied decision":  {ID: randomID(), RequestID: req, Tool: "read", Decision: "denied"},
		"no tool":          {ID: randomID(), RequestID: req, Decision: "allowed"},
		"bad ID":           {ID: "x", RequestID: req, Tool: "read", Decision: "allowed"},
		"bad before":       {ID: randomID(), RequestID: req, Tool: "edit", Decision: "allowed", Before: &Digest{SHA256: "x"}},
	}
	for name, in := range intents {
		if err := p.BeginOperation(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	ok := RequestResult{Outcome: "completed", Upstream: "reported"}
	for name, err := range map[string]error{
		"request number 0":  p.BeginRequest(ctx, randomID(), 0),
		"request bad ID":    p.BeginRequest(ctx, "../x", 2),
		"finished twice":    p.FinishRequest(ctx, req, ok),
		"foreign finish":    p.FinishRequest(ctx, foreign, ok),
		"unknown outcome":   p.FinishRequest(ctx, req, RequestResult{Outcome: "ok", Upstream: "reported"}),
		"unknown upstream":  p.FinishRequest(ctx, req, RequestResult{Outcome: "completed", Upstream: "yes"}),
		"negative usage":    p.FinishRequest(ctx, req, RequestResult{Outcome: "completed", Upstream: "reported", Usage: Usage{Input: i64(-1)}}),
		"control in reason": p.FinishRequest(ctx, req, RequestResult{Outcome: "completed", Upstream: "reported", FinishReason: "\x1b"}),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if s.Failed() {
		t.Fatal("a rejected record failed the store")
	}
	// A constraint violation is a failed write, not a rejected record.
	if err := p.BeginRequest(ctx, randomID(), 1); !errors.Is(err, ErrStorage) || !s.Failed() {
		t.Fatalf("duplicate number: err = %v, failed = %v; want ErrStorage and a failed store", err, s.Failed())
	}
	if after := render(inspect(t, s, p.RunID)); after != before {
		t.Fatalf("rejected records changed the run:\nbefore %s\nafter  %s", before, after)
	}
}

func TestAgentAndTextOnlyRunsRoundTripWithoutAGrant(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	agent := begin(t, s, "", "fix it", agentRun)
	text := begin(t, s, "", "what is this?", textRun)
	if !agent.Tools || text.Tools {
		t.Fatalf("pending tools: agent %v, text-only %v", agent.Tools, text.Tools)
	}
	closePending(t, agent)
	closePending(t, text)
	closeStore(t, s)

	s = open(t, dir)
	for run, want := range map[string]bool{agent.RunID: true, text.RunID: false} {
		rec := inspect(t, s, run)
		if rec.Tools != want || rec.LegacyGrant != nil {
			t.Errorf("run %s: tools %v, legacy grant %+v; want tools %v and no legacy grant", run[:8], rec.Tools, rec.LegacyGrant, want)
		}
	}
	// The storage row the schema requires carries the no-grant marker.
	var rows, marked int
	must(t, rawDB(t, dir).QueryRowContext(t.Context(), "SELECT count(*), count(*) FILTER (WHERE granter = ?) FROM grants", noGrantGranter).
		Scan(&rows, &marked))
	if rows != 2 || marked != 2 {
		t.Fatalf("%d of %d stored rows carry the no-grant marker, want 2 of 2", marked, rows)
	}
}

func TestWorkHistoryHoldsNoTranscriptText(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	const promptSecret, answerSecret = "PROMPT-SENTINEL-7f3a", "ANSWER-SENTINEL-91bc"
	p := begin(t, s, "", "please "+promptSecret, agentRun)
	d := digest("e", 3)
	r := request(t, p, 1, Usage{Input: i64(1)})
	operation(t, p, r, "write", "allowed", nil, edit("out.txt", nil, d))
	must(t, p.Finish(ctx, "result "+answerSecret, "completed"))

	db := rawDB(t, dir)
	tables := tableNames(t, db)
	if len(tables) < 6 {
		t.Fatalf("tables = %v", tables)
	}
	for _, table := range tables {
		dump := dumpTable(t, db, table)
		hasPrompt, hasAnswer := strings.Contains(dump, promptSecret), strings.Contains(dump, answerSecret)
		if table == "messages" {
			if !hasPrompt || !hasAnswer {
				t.Errorf("transcript lacks the text: %s", dump)
			}
			continue
		}
		if hasPrompt || hasAnswer {
			t.Errorf("table %s holds transcript text", table)
		}
	}
}

func tableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT name FROM sqlite_schema WHERE type = 'table'")
	must(t, err)
	defer func() { must(t, rows.Close()) }()
	var tables []string
	for rows.Next() {
		var name string
		must(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	must(t, rows.Err())
	return tables
}

// dumpTable renders every column of every row of table as text.
func dumpTable(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	return dumpQuery(t, db, `SELECT * FROM "`+table+`"`)
}

// columnDump captures the columns tables have now and returns a func that
// renders exactly those columns, so that a migration that adds columns can
// be checked to keep every existing value.
func columnDump(t *testing.T, dir string, tables ...string) func() string {
	t.Helper()
	db := rawDB(t, dir)
	queries := make([]string, len(tables))
	for i, table := range tables {
		queries[i] = "SELECT " + strings.Join(columnsOf(t, db, table), ", ") + ` FROM "` + table + `"`
	}
	return func() string {
		db := rawDB(t, dir)
		var b strings.Builder
		for i, table := range tables {
			fmt.Fprintf(&b, "%s:\n%s", table, dumpQuery(t, db, queries[i]))
		}
		return b.String()
	}
}

// columnsOf returns the quoted column names of table in order.
func columnsOf(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	must(t, err)
	defer func() { must(t, rows.Close()) }()
	var cols []string
	for rows.Next() {
		var name string
		must(t, rows.Scan(&name))
		cols = append(cols, `"`+name+`"`)
	}
	must(t, rows.Err())
	return cols
}

func dumpQuery(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	must(t, err)
	defer func() { must(t, rows.Close()) }()
	cols, err := rows.Columns()
	must(t, err)
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		must(t, rows.Scan(ptrs...))
		for _, v := range vals {
			if raw, ok := v.([]byte); ok {
				v = string(raw)
			}
			fmt.Fprintf(&b, "%v|", v)
		}
		b.WriteString("\n")
	}
	must(t, rows.Err())
	return b.String()
}

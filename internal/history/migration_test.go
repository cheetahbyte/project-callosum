package history

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Indices in migrations of the three migrations that development branches
// each shipped as schema version 8 (spec 0034).
const (
	jobsMigration         = 7
	codeModeMigration     = 8
	contextMasksMigration = 9
)

// latestVersion is the schema version of a fresh store: the shared
// sequence of spec 0034 plus 0011_assistants.sql (spec 0021),
// 0012_project_agency.sql (spec 0036), 0013_automation.sql (spec 0015),
// 0014_recurring_responsibilities.sql (spec 0038), 0015_markdown_memory.sql (spec 0042)
// 0016_run_model_targets.sql and 0017_run_model_choices.sql (spec 0044).
// Version 18 adds message commentary offsets; 19 adds the assistant work
// lookup index; 20 adds job receipts (spec 0047).
// Version 21 adds persistent project agent chats (spec 0050).
// Version 22 adds proactive project session replies (spec 0054).
// Version 23 adds assistant archival (spec 0055).
// Version 24 adds the MCP integration registry (spec 0056).
// Version 25 adds assistant profiles (spec 0057).
// Version 26 adds standalone assistant chats (spec 0058).
// Version 27 links assistant chat turns to the project work they start (spec 0059).
// Version 28 saves assistant avatars (spec 0059).
// Version 29 saves custom avatar definitions (spec 0062).
// Version 30 records message attachments (spec 0069).
// Version 32 records the action of a desktop operation (spec 0076).
// Version 33 stores user questions and answers (spec 0082).
// Version 34 stores conversation settings and permits multiple assistant chat work links per project.
// Version 35 adds queued messages (spec 0093).
// Version 36 records managed workspaces and retirement (spec 0091).
// Version 37 adds the feedback journal (spec 0094).
// Version 38 records assistant event rules and deliveries (spec 0095).
// Version 39 records files attached to a reply (spec 0098).
// Version 40 saves why a run ended without completing.
const latestVersion = 43

// savedHistory is a version 7 store's agent run: one request and two
// settled operations, the rows that branch schemas refer to.
type savedHistory struct {
	conv, run, req, opA, opB string
}

// versionSevenStore writes a store as main wrote it before spec 0034.
func versionSevenStore(t *testing.T, dir string) savedHistory {
	t.Helper()
	ctx := context.Background()
	s, err := openWith(ctx, dir, migrations[:7])
	must(t, err)
	p := begin(t, s, "", "fix the test", agentRun)
	req := request(t, p, 1, Usage{Input: i64(3)})
	a := operation(t, p, req, "read", "allowed", nil, &Settlement{Outcome: "ok", Effect: "none"})
	b := operation(t, p, req, "grep", "allowed", nil, &Settlement{Outcome: "ok", Effect: "none"})
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
	closeStore(t, s)
	return savedHistory{conv: p.ID, run: p.RunID, req: req, opA: a, opB: b}
}

// execClosed runs statements on the store file and closes it again, so
// that the file holds everything written.
func execClosed(t *testing.T, dir string, stmts ...stmt) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, dbName))
	must(t, err)
	execAll(t, db, stmts...)
	must(t, db.Close())
}

// branchStore writes a store as a development branch did: version 7 plus
// one migration labelled version 8, with a row that uses it.
func branchStore(t *testing.T, dir string, mig int) savedHistory {
	t.Helper()
	h := versionSevenStore(t, dir)
	use := map[int]stmt{
		jobsMigration: {`INSERT INTO jobs (id, workspace, instance_id, computer, initiator, grant_mode, granter, grant_via, command_sha256, timeout_ns, state, exit_code, accepted_at, ended_at)
VALUES ('job-1', '/ws', 'inst', 'local', 'user', 'allow_native', 'bob', 'cli_flag', ?, 1000, 'exited', 0, 5, 6)`, []any{strings.Repeat("a", 64)}},
		codeModeMigration:     {"UPDATE operations SET parent_id = ? WHERE id = ?", []any{h.opA, h.opB}},
		contextMasksMigration: {"INSERT INTO context_masks VALUES (?, ?, ?, ?, 42, 7)", []any{h.opA, h.run, h.req, h.run}},
	}[mig]
	execClosed(t, dir, stmt{migrations[mig], nil}, stmt{"PRAGMA user_version = 8", nil}, use)
	return h
}

// schemaText renders every schema object of the store at dir.
func schemaText(t *testing.T, dir string) string {
	t.Helper()
	return dumpQuery(t, rawDB(t, dir), "SELECT type, name, tbl_name, sql FROM sqlite_schema ORDER BY type, name")
}

func freshSchema(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	closeStore(t, open(t, dir))
	return schemaText(t, dir)
}

func TestFreshStoreHasJobsCodeModeAndContextMasks(t *testing.T) {
	dir := t.TempDir()
	closeStore(t, open(t, dir))
	if v := rawVersion(t, dir); v != latestVersion {
		t.Fatalf("version = %d, want %d", v, latestVersion)
	}
	db := rawDB(t, dir)
	for _, name := range []string{"jobs", "jobs_by_workspace", "context_masks", "context_masks_by_run", "code_values"} {
		var n int
		must(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_schema WHERE name = ?", name).Scan(&n))
		if n != 1 {
			t.Errorf("schema object %s present %d times", name, n)
		}
	}
	if cols := strings.Join(columnsOf(t, db, "operations"), ","); !strings.HasSuffix(cols, `"parent_id","action"`) {
		t.Errorf("operations columns = %s, want parent_id and action last", cols)
	}
}

func TestVersionSevenStoreUpgradesToSharedSchemaWithHistoryIntact(t *testing.T) {
	dir := t.TempDir()
	h := versionSevenStore(t, dir)
	dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != latestVersion {
		t.Fatalf("version = %d, want %d", v, latestVersion)
	}
	if got, want := schemaText(t, dir), freshSchema(t); got != want {
		t.Fatalf("upgraded schema differs from a fresh store:\ngot  %s\nwant %s", got, want)
	}
	if after := dump(); after != before {
		t.Fatalf("upgrade changed saved history:\nbefore %s\nafter  %s", before, after)
	}
	if rec := inspect(t, s, h.run); rec.Outcome != "completed" || kinds(rec.Entries) != "ROO" {
		t.Fatalf("upgraded run = %+v", rec)
	}
	p := begin(t, s, h.conv, "continue", agentRun)
	if p.FollowsRunID != h.run || len(p.Prior) != 1 || p.Prior[0].Answer != "done" {
		t.Fatalf("continuation = %+v", p)
	}
}

func TestBranchVersionEightStoreReconcilesKeepingItsRows(t *testing.T) {
	want := freshSchema(t)
	cases := map[string]struct {
		mig  int
		kept string // a query over the branch's own rows and its expected dump
		rows func(h savedHistory) string
	}{
		"jobs": {jobsMigration, "SELECT id, state, exit_code FROM jobs",
			func(savedHistory) string { return "job-1|exited|0|\n" }},
		"code mode": {codeModeMigration, "SELECT id, parent_id FROM operations WHERE parent_id IS NOT NULL",
			func(h savedHistory) string { return h.opB + "|" + h.opA + "|\n" }},
		"context masks": {contextMasksMigration, "SELECT operation_id, request_id, bytes FROM context_masks",
			func(h savedHistory) string { return h.opA + "|" + h.req + "|42|\n" }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			h := branchStore(t, dir, c.mig)
			dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
			before := dump()

			s := open(t, dir)
			if v := rawVersion(t, dir); v != latestVersion {
				t.Fatalf("version = %d, want %d", v, latestVersion)
			}
			if got := schemaText(t, dir); got != want {
				t.Fatalf("reconciled schema differs from a fresh store:\ngot  %s\nwant %s", got, want)
			}
			if after := dump(); after != before {
				t.Fatalf("reconciliation changed data:\nbefore %s\nafter  %s", before, after)
			}
			if got := dumpQuery(t, rawDB(t, dir), c.kept); got != c.rows(h) {
				t.Fatalf("branch rows = %q, want %q", got, c.rows(h))
			}
			if rec := inspect(t, s, h.run); rec.Outcome != "completed" || kinds(rec.Entries) != "ROO" {
				t.Fatalf("reconciled run = %+v", rec)
			}
			closeStore(t, s)
			// Reopening a reconciled store changes nothing.
			closeStore(t, open(t, dir))
			if after := dump(); after != before {
				t.Fatalf("reopen changed data:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

func TestUnknownVersionEightStoreIsRefusedUnchanged(t *testing.T) {
	cases := map[string]string{
		"nothing added":        "",
		"two branch schemas":   migrations[codeModeMigration] + migrations[contextMasksMigration],
		"edited jobs table":    strings.Replace(migrations[jobsMigration], "CHECK (timeout_ns > 0)", "", 1),
		"jobs and more":        migrations[jobsMigration] + "CREATE TABLE automations (id TEXT PRIMARY KEY) STRICT;",
		"another branch table": "CREATE TABLE assistants (id TEXT PRIMARY KEY) STRICT;",
	}
	for name, sql := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			versionSevenStore(t, dir)
			execClosed(t, dir, stmt{sql + "PRAGMA user_version = 8;", nil})
			path := filepath.Join(dir, dbName)
			before, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
			must(t, err)

			s, err := Open(context.Background(), dir)
			if err == nil {
				closeStore(t, s)
			}
			if !errors.Is(err, ErrDiverged) {
				t.Fatalf("err = %v, want ErrDiverged", err)
			}
			after, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
			must(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("refused store was modified")
			}
		})
	}
}

func TestReconciliationThatMissesTheSharedSchemaRollsBack(t *testing.T) {
	// Contested migrations whose order matters: a store that holds the
	// second one would end with a different table p than a fresh store.
	migs := append(slices.Clone(migrations[:7]),
		"CREATE TABLE IF NOT EXISTS p (a);",
		"CREATE TABLE IF NOT EXISTS p (a, b);",
		"CREATE TABLE r (x);")
	dir := t.TempDir()
	versionSevenStore(t, dir)
	execClosed(t, dir, stmt{migs[8] + "PRAGMA user_version = 8;", nil})
	before := dumpAll(t, dir)
	schema := schemaText(t, dir)

	s, err := openWith(context.Background(), dir, migs)
	if err == nil {
		closeStore(t, s)
	}
	if !errors.Is(err, ErrDiverged) {
		t.Fatalf("err = %v, want ErrDiverged", err)
	}
	if v := rawVersion(t, dir); v != 8 {
		t.Fatalf("version = %d, want 8", v)
	}
	if got := schemaText(t, dir); got != schema {
		t.Fatalf("schema changed:\nbefore %s\nafter  %s", schema, got)
	}
	if after := dumpAll(t, dir); after != before {
		t.Fatalf("data changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestVersionTenStoreUpgradesToAssistantsWithHistoryIntact(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := openWith(ctx, dir, migrations[:10])
	must(t, err)
	p := begin(t, s, "", "fix the test", agentRun)
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
	closeStore(t, s)
	dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
	before := dump()

	s = open(t, dir)
	if v := rawVersion(t, dir); v != latestVersion {
		t.Fatalf("version = %d, want %d", v, latestVersion)
	}
	if got, want := schemaText(t, dir), freshSchema(t); got != want {
		t.Fatalf("upgraded schema differs from a fresh store:\ngot  %s\nwant %s", got, want)
	}
	if after := dump(); after != before {
		t.Fatalf("upgrade changed saved history:\nbefore %s\nafter  %s", before, after)
	}
	if rec := inspect(t, s, p.RunID); rec.Outcome != "completed" {
		t.Fatalf("upgraded run = %+v", rec)
	}
	// The upgraded store can admit and link new assistant work.
	a, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/ws", "keep tests green")
	must(t, err)
	_, err = s.BeginAssistantWork(ctx, "/ws", r.ID, "t1", "req-t1")
	must(t, err)
	p, err = s.Begin(ctx, bind("/ws"), "", "keep tests green", Options{Tools: true, ClientRequest: "req-t1", AssistantTriggerID: "t1"})
	must(t, err)
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
	v, err := s.ViewAssistant(ctx, a.ID)
	must(t, err)
	if w := v.Responsibilities[0].Work; len(w) != 1 || w[0].RunID != p.RunID || w[0].Outcome != "completed" {
		t.Fatalf("work = %+v", w)
	}
}

func TestOlderBuildRefusesAssistantStoreUnchanged(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	_, err := s.CreateAssistant(context.Background(), "ada")
	must(t, err)
	closeStore(t, s)
	path := filepath.Join(dir, dbName)
	before, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
	must(t, err)

	old, err := openWith(context.Background(), dir, migrations[:10])
	if err == nil {
		closeStore(t, old)
	}
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	after, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("refused store was modified")
	}
}

func TestVersionElevenStoreUpgradesToProjectAgencyWithHistoryIntact(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := openWith(ctx, dir, migrations[:11])
	must(t, err)
	p := begin(t, s, "", "fix the test", agentRun)
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
	// Seed the old assistant row using its schema, not today's queries.
	const assistantID = "0123456789abcdef0123456789abcdef"
	_, err = s.db.ExecContext(ctx, `INSERT INTO assistants (id, name, created_at) VALUES (?, 'ada', 1)`, assistantID)
	must(t, err)
	closeStore(t, s)
	dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
	before := dump()

	s = open(t, dir)
	if v := rawVersion(t, dir); v != latestVersion {
		t.Fatalf("version = %d, want %d", v, latestVersion)
	}
	if got, want := schemaText(t, dir), freshSchema(t); got != want {
		t.Fatalf("upgraded schema differs from a fresh store:\ngot  %s\nwant %s", got, want)
	}
	if after := dump(); after != before {
		t.Fatalf("upgrade changed saved history:\nbefore %s\nafter  %s", before, after)
	}
	// The earlier conversation and assistant join a project of the new schema.
	if _, err = s.MigrateAssistantFiles(ctx); err != nil {
		t.Fatal(err)
	}
	pr, err := s.CreateProject(ctx, "/ws", "callosum")
	must(t, err)
	_, err = s.AddProjectAgent(ctx, pr.ID, assistantID)
	must(t, err)
	w, err := s.TakeOver(ctx, "/ws", pr.ID, assistantID, p.ID)
	must(t, err)
	if w.ConversationID != p.ID || w.FromRunID != p.RunID {
		t.Fatalf("takeover of the upgraded conversation = %+v", w)
	}
}

func TestOlderBuildRefusesProjectStoreUnchanged(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	_, err := s.CreateProject(context.Background(), "/ws", "callosum")
	must(t, err)
	closeStore(t, s)
	path := filepath.Join(dir, dbName)
	before, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
	must(t, err)

	old, err := openWith(context.Background(), dir, migrations[:11])
	if err == nil {
		closeStore(t, old)
	}
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	after, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("refused store was modified")
	}
}

func TestVersionTwentyThreeStoreAddsStandaloneAssistantChat(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	s, err := openWith(ctx, dir, migrations[:23])
	must(t, err)
	a := oldAssistant(t, s, "ada")
	closeStore(t, s)

	s = open(t, dir)
	if _, err = s.MigrateAssistantFiles(ctx); err != nil {
		t.Fatal(err)
	}
	id, _, err := s.AssistantChatTarget(ctx, a.ID)
	must(t, err)
	if id != "" {
		t.Fatalf("upgrade created a chat: %s", id)
	}
	b := bind("/private")
	p, err := s.Begin(ctx, b, "", "first turn", Options{AssistantChatID: a.ID, ClientRequest: "chat-1"})
	must(t, err)
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)

	// A second caller that prepared while the chat was still empty cannot
	// commit a second conversation. The generic continuation path cannot
	// bypass standalone identity and memory handling either.
	if extra, err := s.Begin(ctx, b, "", "stale first turn", Options{AssistantChatID: a.ID, ClientRequest: "chat-2"}); !errors.Is(err, ErrAssistantChatTarget) {
		t.Fatalf("second first turn: %v, %v", extra, err)
	}
	if extra, err := s.Begin(ctx, b, p.ID, "generic turn", Options{ClientRequest: "generic"}); !errors.Is(err, ErrAssistantChatTarget) {
		t.Fatalf("generic continuation: %v, %v", extra, err)
	}
	if chats, err := s.List(ctx, b.Workspace); err != nil || len(chats) != 1 || chats[0].ID != p.ID {
		t.Fatalf("saved chat: %+v, %v", chats, err)
	}
}

func TestVersionTwentySixStoreLinksAssistantChatWorkToItsSourceTurn(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	s, err := openWith(ctx, dir, migrations[:26])
	must(t, err)
	// Today's queries need the column of version 31 to seed this store.
	_, err = s.db.ExecContext(ctx, `ALTER TABLE assistants ADD COLUMN files_ready INTEGER NOT NULL DEFAULT 0`)
	must(t, err)
	a, err := s.CreateAssistant(ctx, "callo")
	must(t, err)
	project, err := s.CreateProject(ctx, "/crumble", "crumble")
	must(t, err)
	_, err = s.AddProjectAgent(ctx, project.ID, a.ID)
	must(t, err)
	b := bind("/private")
	p, err := s.Begin(ctx, b, "", "start it", Options{AssistantChatID: a.ID, ClientRequest: "chat-1"})
	must(t, err)
	must(t, p.Finish(ctx, "starting", "completed"))
	closePending(t, p)
	_, err = s.db.ExecContext(ctx, `ALTER TABLE assistants DROP COLUMN files_ready`)
	must(t, err)
	closeStore(t, s)

	s = open(t, dir)
	if _, err = s.MigrateAssistantFiles(ctx); err != nil {
		t.Fatal(err)
	}
	projects, err := s.AssistantProjects(ctx, a.ID)
	must(t, err)
	if len(projects) != 1 || projects[0].Workspace != "/crumble" {
		t.Fatalf("assigned projects: %+v", projects)
	}
	must(t, s.RecordAssistantChatWork(ctx, a.ID, p.RunID, project.ID, "/crumble", "w1"))
	must(t, s.RecordAssistantChatWork(ctx, a.ID, p.RunID, project.ID, "/crumble", "w1"))

	other := bind("/elsewhere")
	q, err := s.Begin(ctx, other, "", "not a chat", Options{ClientRequest: "plain"})
	must(t, err)
	must(t, q.Finish(ctx, "done", "completed"))
	closePending(t, q)
	if foreignErr := s.RecordAssistantChatWork(ctx, a.ID, q.RunID, project.ID, "/crumble", "w2"); !errors.Is(foreignErr, ErrAssistantChatSource) {
		t.Fatalf("foreign source turn: %v", foreignErr)
	}
	_, err = s.RemoveProjectAgent(ctx, project.ID, a.ID)
	must(t, err)
	if removedErr := s.RecordAssistantChatWork(ctx, a.ID, p.RunID, project.ID, "/crumble", "w3"); !errors.Is(removedErr, ErrNotProjectAgent) {
		t.Fatalf("removed association: %v", removedErr)
	}
	if works, err := s.AssistantChatWorks(ctx, a.ID); err != nil || len(works) != 0 {
		t.Fatalf("unadmitted work should not be listed: %+v, %v", works, err)
	}

	for _, o := range []Options{
		{ClientRequest: "neither", ProjectSessionReplyTo: q.RunID},
		{ClientRequest: "both", ProjectSessionReplyTo: q.RunID, AssistantChatID: a.ID, ProjectTurnWorkID: "w1"},
	} {
		if _, beginErr := s.Begin(ctx, b, p.ID, "report", o); !errors.Is(beginErr, ErrInvalid) {
			t.Fatalf("%s: %v", o.ClientRequest, beginErr)
		}
	}
}

func TestConversationSettingsMigrationPreservesAssistantChatWork(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := openWith(ctx, dir, migrations[:33])
	must(t, err)
	p := begin(t, s, "", "old prompt", agentRun)
	must(t, p.Finish(ctx, "old reply", "completed"))
	closePending(t, p)
	execAll(t, s.db,
		stmt{`INSERT INTO assistants (id, name, created_at) VALUES ('a', 'Ada', 1)`, nil},
		stmt{`INSERT INTO projects (id, name, created_at) VALUES ('p', 'Project', 1)`, nil},
		stmt{`INSERT INTO assistant_chat_work VALUES ('w1', ?, 'a', 'p', '/first')`, []any{p.RunID}},
	)
	closeStore(t, s)
	s = open(t, dir)
	defer closeStore(t, s)
	var workspace string
	must(t, s.db.QueryRowContext(ctx, `SELECT workspace FROM assistant_chat_work WHERE work_id = 'w1' AND source_run_id = ? AND assistant_id = 'a' AND project_id = 'p'`, p.RunID).Scan(&workspace))
	if workspace != "/first" {
		t.Fatalf("migrated workspace = %q", workspace)
	}
	if _, insertErr := s.db.ExecContext(ctx, `INSERT INTO assistant_chat_work VALUES ('w2', ?, 'a', 'p', '/second')`, p.RunID); insertErr != nil {
		t.Fatalf("second link: %v", insertErr)
	}
	if _, insertErr := s.db.ExecContext(ctx, `INSERT INTO assistant_chat_work VALUES ('w1', ?, 'a', 'p', '/duplicate')`, p.RunID); insertErr == nil {
		t.Fatal("duplicate primary key accepted")
	}
	if _, insertErr := s.db.ExecContext(ctx, `INSERT INTO assistant_chat_work VALUES ('w3', 'missing', 'a', 'p', '/bad')`); insertErr == nil {
		t.Fatal("missing source run accepted")
	}
	machine, err := s.ConversationMachine(ctx, "/ws", p.ID)
	if err != nil || machine != "" {
		t.Fatalf("legacy machine = %q (%v)", machine, err)
	}
}

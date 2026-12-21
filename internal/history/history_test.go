package history

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAssistantAdmissionCommitsItsLink(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	a, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/ws", "triage issues")
	must(t, err)
	_, err = s.BeginAssistantWork(ctx, "/ws", r.ID, "triage", "assistant-trigger:triage")
	must(t, err)
	p, err := s.Begin(ctx, bind("/ws"), "", "triage issues", Options{
		Tools: true, ClientRequest: "assistant-trigger:triage", AssistantTriggerID: "triage",
	})
	must(t, err)
	t.Cleanup(func() { closePending(t, p) })
	_, err = s.EndResponsibility(ctx, "/ws", r.ID)
	must(t, err)
	// No runtime observer or recovery has run. The acceptance transaction
	// itself must have recorded the link, not inferred it from a request ID.
	rows, err := s.q.GetAssistantWork(ctx, "triage")
	must(t, err)
	if len(rows) != 1 || rows[0].RunID.String != p.RunID || rows[0].ConversationID.String != p.ID {
		t.Fatalf("durable link = %+v, want run %s, conversation %s", rows, p.RunID, p.ID)
	}
}

func TestMatchingRequestIDDoesNotAttributeAnOrdinaryRunToAssistantWork(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	a, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/ws", "triage issues")
	must(t, err)
	const triggerID, requestID, prompt = "triage", "assistant-trigger:triage", "triage issues"
	_, err = s.BeginAssistantWork(ctx, "/ws", r.ID, triggerID, requestID)
	must(t, err)
	// Same workspace, request ID, interaction kind and prompt, but not
	// admitted as assistant work.
	o := Options{Tools: true, ClientRequest: requestID}
	p, err := s.Begin(ctx, bind("/ws"), "", prompt, o)
	must(t, err)
	t.Cleanup(func() { closePending(t, p) })
	w, err := s.AssistantWork(ctx, triggerID)
	must(t, err)
	if w.RunID != "" || w.ConversationID != "" || w.Outcome != "" {
		t.Errorf("work = %+v, want an unaccepted trigger", w)
	}
	_, err = s.BeginAssistantWork(ctx, "/ws", r.ID, triggerID, requestID)
	if !errors.Is(err, ErrTriggerReused) {
		t.Errorf("retry brief = %v, want ErrTriggerReused", err)
	}
	o.AssistantTriggerID = triggerID
	_, err = s.Begin(ctx, bind("/ws"), "", prompt, o)
	if !errors.Is(err, ErrTriggerReused) {
		t.Errorf("retry admission = %v, want ErrTriggerReused, not a duplicate of the unrelated run", err)
	}
}

// The test binary doubles as a separate process for cross-process cases.
func TestMain(m *testing.M) {
	if mode := os.Getenv("HISTORY_HELPER"); mode != "" {
		os.Exit(helper(mode, os.Getenv("HISTORY_DIR"), os.Getenv("HISTORY_ARG")))
	}
	os.Exit(m.Run())
}

func helper(mode, dir, arg string) int {
	ctx := context.Background()
	s, err := Open(ctx, dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	switch mode {
	case "open":
		return 0
	case "turn":
		p, err := s.Begin(ctx, bind("/ws"), "", arg, opts(textRun))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 3
		}
		if err := p.Finish(ctx, "answer to "+arg, "completed"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 4
		}
		fmt.Print(p.ID)
		return 0
	case "accept-then-die":
		// Accept a continuation, then exit abruptly while holding the turn.
		p, err := s.Begin(ctx, bind("/ws"), arg, "never answered", opts(textRun))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 3
		}
		fmt.Print(p.RunID)
		os.Exit(0)
	case "recover-killed":
		// Sweep, and SIGKILL the process inside the nth recovery
		// transaction: its row is written, the commit has not run and the
		// conversation lock is held.
		want, err := strconv.Atoi(arg)
		if err != nil {
			return 1
		}
		hits := 0
		s.fault = func(op string) error {
			if op == "record recovery" {
				if hits++; hits == want {
					p, _ := os.FindProcess(os.Getpid())
					_ = p.Kill()
					select {} // never commit
				}
			}
			return nil
		}
		_, _, _ = s.Recover(ctx)
		return 5 // not killed
	}
	return 1
}

func runHelper(t *testing.T, mode, dir, arg string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Env = append(os.Environ(), "HISTORY_HELPER="+mode, "HISTORY_DIR="+dir, "HISTORY_ARG="+arg)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, errOut.String())
	}
	return out.String(), nil
}

// Run kinds for Options.Tools: an agent run offered the workspace tools,
// or a text-only run offered none.
const (
	agentRun = true
	textRun  = false
)

// opts returns options for a run of kind tools with a fresh client request ID.
func opts(tools bool) Options {
	return Options{Tools: tools, ClientRequest: randomID()}
}

// brief renders turns without run IDs and replies, for text-only checks.
func brief(turns []Turn) string {
	out := ""
	for _, t := range turns {
		out += fmt.Sprintf("{%q %q %s}", t.Prompt, t.Answer, t.Outcome)
	}
	return out
}

func bind(ws string) Binding {
	return Binding{Workspace: ws, Endpoint: "http://127.0.0.1:9/v1", Upstream: "openai", Model: "m1"}
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { closeStore(t, s) })
	return s
}

func turn(t *testing.T, s *Store, b Binding, id, prompt, answer, outcome string) *Pending {
	t.Helper()
	ctx := context.Background()
	p, err := s.Begin(ctx, b, id, prompt, opts(textRun))
	if err != nil {
		t.Fatalf("Begin(%q): %v", prompt, err)
	}
	defer closePending(t, p)
	if err := p.Finish(ctx, answer, outcome); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	return p
}

func show(t *testing.T, s *Store, ws, id string) []Turn {
	t.Helper()
	turns, err := s.Show(context.Background(), ws, id)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	return turns
}

func list(t *testing.T, s *Store, ws string) []Summary {
	t.Helper()
	got, err := s.List(context.Background(), ws)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return got
}

func rawVersion(t *testing.T, dir string) int {
	t.Helper()
	var v int
	if err := rawDB(t, dir).QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// rawDB opens the store file directly, bypassing the package.
func rawDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func closeStore(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Error(err)
	}
}

func closePending(t *testing.T, p *Pending) {
	t.Helper()
	if err := p.Close(); err != nil {
		t.Error(err)
	}
}

func TestOpenCreatesPrivateStoreThatAnotherProcessReads(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home", "callosum")
	id, err := runHelper(t, "turn", dir, "hello from child")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, dbName): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", path, info.Mode().Perm(), want)
		}
	}
	s := open(t, dir)
	got := show(t, s, "/ws", id)
	want := []Turn{{Prompt: "hello from child", Answer: "answer to hello from child", Outcome: "completed"}}
	if brief(got) != brief(want) {
		t.Fatalf("turns = %+v, want %+v", got, want)
	}
}

func TestConcurrentFirstOpenAcrossProcessesMigratesOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		wg.Go(func() {
			if _, err := runHelper(t, "open", dir, ""); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if v := rawVersion(t, dir); v != len(migrations) {
		t.Fatalf("schema version = %d, want %d", v, len(migrations))
	}
}

func TestReopenKeepsLogicalContents(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	p := turn(t, s, bind("/ws"), "", "q", "a", "completed")
	before := list(t, s, "/ws")
	closeStore(t, s)
	s2 := open(t, dir)
	after := list(t, s2, "/ws")
	if fmt.Sprint(before) != fmt.Sprint(after) || len(after) != 1 || after[0].ID != p.ID {
		t.Fatalf("after reopen %+v, before %+v", after, before)
	}
}

func TestFailedMigrationStopsAtLastSuccessfulBoundary(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	good := migrations
	extra := "CREATE TABLE extra (x INTEGER);"
	bad := "CREATE TABLE half (x INTEGER); INSERT INTO missing VALUES (1);"
	with := func(more ...string) []string { return append(append([]string(nil), good...), more...) }

	s, err := openWith(ctx, dir, good)
	if err != nil {
		t.Fatal(err)
	}
	p := turn(t, s, bind("/ws"), "", "kept", "yes", "completed")
	closeStore(t, s)

	_, err = openWith(ctx, dir, with(extra, bad))
	if !errors.Is(err, ErrStorage) {
		t.Fatalf("err = %v, want ErrStorage", err)
	}
	if v := rawVersion(t, dir); v != len(good)+1 {
		t.Fatalf("version = %d, want %d", v, len(good)+1)
	}
	db := rawDB(t, dir)
	for name, want := range map[string]int{"half": 0, "extra": 1} {
		var n int
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name = ?", name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("table %s present %d times, want %d: migration boundary not kept", name, n, want)
		}
	}

	s2, err := openWith(ctx, dir, with(extra))
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore(t, s2)
	if got := show(t, s2, "/ws", p.ID); len(got) != 1 || got[0].Prompt != "kept" {
		t.Fatalf("data after failed migration = %+v", got)
	}
}

func TestOpenRefusesUnreadableStoresWithoutChangingThem(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(t *testing.T, path string) error{
		"not a database": func(_ *testing.T, path string) error {
			return os.WriteFile(path, bytes.Repeat([]byte("garbage!"), 1024), 0o600)
		},
		"newer schema": func(t *testing.T, path string) error {
			t.Helper()
			_, err := rawDB(t, filepath.Dir(path)).ExecContext(t.Context(), "CREATE TABLE future (x); PRAGMA user_version = 99; PRAGMA application_id = 0x43414c4f;")
			return err
		},
		"foreign database": func(t *testing.T, path string) error {
			t.Helper()
			_, err := rawDB(t, filepath.Dir(path)).ExecContext(t.Context(), "CREATE TABLE notes (x);")
			return err
		},
	}
	want := map[string]error{"not a database": ErrUnreadable, "newer schema": ErrUnsupported, "foreign database": ErrUnreadable}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, dbName)
			if err := seed(t, path); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
			_, err := Open(ctx, dir)
			if !errors.Is(err, want[name]) {
				t.Fatalf("err = %v, want %v", err, want[name])
			}
			after, _ := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
			if !bytes.Equal(before, after) {
				t.Fatal("store was modified")
			}
		})
	}
}

func TestBeginRejectsInvalidInputWithoutCreatingAnything(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	for name, b := range map[string]Binding{
		"no workspace": {Endpoint: "e", Upstream: "u", Model: "m"},
		"no model":     {Workspace: "/ws", Endpoint: "e", Upstream: "u"},
	} {
		if _, err := s.Begin(ctx, b, "", "q", opts(textRun)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.Begin(ctx, bind("/ws"), "", "", opts(textRun)); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty prompt: err = %v", err)
	}
	if got := list(t, s, "/ws"); len(got) != 0 {
		t.Fatalf("rejected input created %+v", got)
	}
}

func TestAcceptedTurnIsVisibleBeforeFinishAndFailureIsRecorded(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p, err := s.Begin(ctx, bind("/ws"), "", "will fail", opts(textRun))
	if err != nil {
		t.Fatal(err)
	}
	defer closePending(t, p)
	if p.ID == "" || p.RunID == "" || p.ID == p.RunID || len(p.Prior) != 0 {
		t.Fatalf("pending = %+v", p)
	}
	// Reads do not wait on the open turn.
	if got := show(t, s, "/ws", p.ID); len(got) != 1 || got[0].Outcome != OutcomeUnfinished {
		t.Fatalf("during turn = %+v", got)
	}
	if got := list(t, s, "/ws"); len(got) != 1 || got[0].State != OutcomeUnfinished {
		t.Fatalf("list during turn = %+v", got)
	}
	if err := p.Finish(ctx, "", "failed"); err != nil {
		t.Fatal(err)
	}
	got := show(t, s, "/ws", p.ID)
	if brief(got) != brief([]Turn{{Prompt: "will fail", Outcome: "failed"}}) || got[0].RunID != p.RunID {
		t.Fatalf("after failure = %+v", got)
	}
	if err := p.Finish(ctx, "again", "completed"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second Finish err = %v", err)
	}
}

func TestFinishRejectsUnknownOutcomeAndCloseStillReleases(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p, err := s.Begin(ctx, bind("/ws"), "", "q", opts(textRun))
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Finish(ctx, "a", "done"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if err = p.Close(); err != nil {
		t.Fatal(err)
	}
	if err = p.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	next, err := s.Begin(ctx, bind("/ws"), p.ID, "next", opts(textRun))
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	defer closePending(t, next)
	// The abandoned turn's owner is gone, so continuing recovers it first.
	if len(next.Prior) != 1 || next.Prior[0].Outcome != "interrupted" || len(next.Recovered) != 1 {
		t.Fatalf("prior = %+v", next.Prior)
	}
}

func TestContinuationSeesPriorTurnsInOrder(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	first := turn(t, s, bind("/ws"), "", "Grüße 🌍", "Hallo", "completed")
	turn(t, s, bind("/ws"), first.ID, "stop early", "partial te", "cancelled")
	closeStore(t, s)

	s = open(t, dir)
	p, err := s.Begin(context.Background(), bind("/ws"), first.ID, "third", opts(textRun))
	if err != nil {
		t.Fatal(err)
	}
	defer closePending(t, p)
	want := []Turn{
		{Prompt: "Grüße 🌍", Answer: "Hallo", Outcome: "completed"},
		{Prompt: "stop early", Answer: "partial te", Outcome: "cancelled"},
	}
	if p.ID != first.ID || p.RunID == first.RunID || brief(p.Prior) != brief(want) {
		t.Fatalf("pending = %+v", p)
	}
}

// An inspection probe or recovery sweep holds a conversation lock only
// briefly; a continuation started meanwhile is not refused as a conflict.
func TestBrieflyHeldLockDoesNotRefuseContinuation(t *testing.T) {
	s := open(t, t.TempDir())
	c := turn(t, s, bind("/ws"), "", "q", "a", "completed")
	probe, err := lockTry(s.root, "turns/"+c.ID+".lock")
	if err != nil {
		t.Fatal(err)
	}
	// Release the probe only once Begin has found the lock busy.
	var busy int
	lockBusy = func(string) {
		if busy++; busy == 1 {
			_ = probe.Close()
		}
	}
	t.Cleanup(func() { lockBusy = nil })
	p, err := s.Begin(context.Background(), bind("/ws"), c.ID, "follow-up", opts(textRun))
	if err != nil {
		t.Fatal(err)
	}
	closePending(t, p)
	if busy != 1 {
		t.Fatalf("busy attempts = %d, want 1", busy)
	}
}

func TestConcurrentContinuationOfSameConversationConflicts(t *testing.T) {
	s := open(t, t.TempDir())
	other := open(t, s.root.Name()) // a second handle stands in for another process
	ctx := context.Background()
	c := turn(t, s, bind("/ws"), "", "q", "a", "completed")
	p, err := s.Begin(ctx, bind("/ws"), c.ID, "first writer", opts(textRun))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Begin(ctx, bind("/ws"), c.ID, "second writer", opts(textRun)); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	// An independent conversation proceeds meanwhile.
	turn(t, other, bind("/ws"), "", "independent", "ok", "completed")
	closePending(t, p)
	turn(t, other, bind("/ws"), c.ID, "after release", "ok", "completed")
	got := show(t, s, "/ws", c.ID)
	if len(got) != 3 || got[1].Prompt != "first writer" || got[2].Prompt != "after release" {
		t.Fatalf("turns = %+v", got)
	}
}

func TestProcessDeathReleasesTurnAndKeepsAcceptedPrompt(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	c := turn(t, s, bind("/ws"), "", "q", "a", "completed")
	if _, err := runHelper(t, "accept-then-die", dir, c.ID); err != nil {
		t.Fatal(err)
	}
	got := show(t, s, "/ws", c.ID)
	if len(got) != 2 || brief(got[1:]) != brief([]Turn{{Prompt: "never answered", Outcome: OutcomeUnfinished}}) {
		t.Fatalf("turns = %+v", got)
	}
	turn(t, s, bind("/ws"), c.ID, "after crash", "ok", "completed")
}

func TestListIsScopedOrderedAndStable(t *testing.T) {
	s := open(t, t.TempDir())
	tied := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return tied }
	a := turn(t, s, bind("/a"), "", "same", "x", "completed")
	b := turn(t, s, bind("/a"), "", "same", "x", "completed")
	other := turn(t, s, bind("/b"), "", "elsewhere", "x", "completed")
	if a.ID == b.ID {
		t.Fatal("identical prompts share an ID")
	}
	got := list(t, s, "/a")
	if len(got) != 2 || got[0].ID != b.ID || got[1].ID != a.ID || !got[0].Updated.Equal(tied) || got[0].State != "completed" {
		t.Fatalf("list = %+v", got)
	}
	turn(t, s, bind("/a"), a.ID, "bump", "", "failed")
	got = list(t, s, "/a")
	if got[0].ID != a.ID || got[0].State != "failed" {
		t.Fatalf("after continuation list = %+v", got)
	}
	if _, err := s.Show(context.Background(), "/a", other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-workspace Show err = %v", err)
	}
	if _, err := s.Begin(context.Background(), bind("/a"), other.ID, "q", opts(textRun)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-workspace Begin err = %v", err)
	}
	// Show does not change recency.
	show(t, s, "/a", b.ID)
	if got := list(t, s, "/a"); got[0].ID != a.ID {
		t.Fatal("Show changed recency")
	}
}

func TestIDPrefixResolvesOnlyWhenUnique(t *testing.T) {
	s := open(t, t.TempDir())
	p := turn(t, s, bind("/ws"), "", "q", "a", "completed")
	if got := show(t, s, "/ws", strings.ToUpper(p.ID[:8])); len(got) != 1 {
		t.Fatalf("prefix show = %+v", got)
	}
	ctx := context.Background()
	for _, id := range []string{"", p.ID[:minPrefix-1], "../../x", p.ID + "0", "zzzzzzzz"} {
		if _, err := s.Show(ctx, "/ws", id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Show(%q) err = %v, want ErrNotFound", id, err)
		}
	}
	// Force a shared prefix with a second, deterministic ID.
	s.newID = func() string { return p.ID[:minPrefix] + strings.Repeat("0", idLen-minPrefix) }
	q := turn(t, s, bind("/ws"), "", "q2", "a", "completed")
	if q.ID == p.ID {
		t.Skip("generated collision")
	}
	if _, err := s.Show(ctx, "/ws", p.ID[:minPrefix]); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("err = %v, want ErrAmbiguous", err)
	}
}

func TestContinuationRejectsChangedBinding(t *testing.T) {
	s := open(t, t.TempDir())
	c := turn(t, s, bind("/ws"), "", "q", "a", "completed")
	for _, change := range []func(*Binding){
		func(b *Binding) { b.Model = "m2" },
		func(b *Binding) { b.Endpoint = "http://other/v1" },
		func(b *Binding) { b.Upstream = "anthropic" },
	} {
		b := bind("/ws")
		change(&b)
		if _, err := s.Begin(context.Background(), b, c.ID, "q", opts(textRun)); !errors.Is(err, ErrMismatch) {
			t.Errorf("binding %+v err = %v, want ErrMismatch", b, err)
		}
	}
	if got := show(t, s, "/ws", c.ID); len(got) != 1 {
		t.Fatalf("rejected continuation recorded %+v", got)
	}
}

func TestErrorsDoNotLeakContent(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p, err := s.Begin(ctx, bind("/ws"), "", "secret-prompt", opts(textRun))
	if err != nil {
		t.Fatal(err)
	}
	defer closePending(t, p)
	closeStore(t, s)
	err = p.Finish(ctx, "secret-answer sk-123", "completed")
	if !errors.Is(err, ErrStorage) {
		t.Fatalf("err = %v, want ErrStorage", err)
	}
	if msg := err.Error(); strings.Contains(msg, "secret") || strings.Contains(msg, "sk-123") || strings.Contains(msg, "INSERT") {
		t.Fatalf("error leaks content: %q", msg)
	}
}

func TestCancelledContextAcceptsNothing(t *testing.T) {
	s := open(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Begin(ctx, bind("/ws"), "", "q", opts(textRun)); err == nil {
		t.Fatal("Begin succeeded with cancelled context")
	}
	if got := list(t, s, "/ws"); len(got) != 0 {
		t.Fatalf("cancelled Begin recorded %+v", got)
	}
}

func TestFTS5Available(t *testing.T) {
	s := open(t, t.TempDir())
	if _, err := s.db.ExecContext(t.Context(), "CREATE VIRTUAL TABLE temp.probe USING fts5(body); INSERT INTO temp.probe VALUES ('durable history');"); err != nil {
		t.Fatalf("fts5: %v", err)
	}
	var n int
	if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM temp.probe WHERE probe MATCH 'durable'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("match = %d, %v", n, err)
	}
}

package history

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func jobRequest(workspace string) JobRequest {
	return JobRequest{Workspace: workspace, CommandSHA256: strings.Repeat("a", 64), Timeout: time.Minute}
}

// job reads a job of workspace "/ws".
func job(t *testing.T, s *Store, id string) JobRecord {
	t.Helper()
	r, err := s.Job(context.Background(), "/ws", id)
	must(t, err)
	return r
}

func TestJobLifecycleIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, other := open(t, dir), open(t, dir)

	owner, err := s.AcceptJob(ctx, jobRequest("/ws"))
	must(t, err)
	r := job(t, other, owner.ID)
	if r.State != JobAccepted || !r.Live || r.Settled() || r.Timeout != time.Minute || r.ExitCode != nil {
		t.Fatalf("accepted job = %+v", r)
	}
	must(t, owner.Started(ctx, 4242))
	if r = job(t, other, owner.ID[:8]); r.State != JobRunning || r.PID != 4242 || r.StartedAt.IsZero() {
		t.Fatalf("running job = %+v", r)
	}

	// A second client records a stop; only the owner reads it as its own.
	asked, err := owner.StopRequested(ctx)
	if err != nil || asked {
		t.Fatalf("StopRequested before a request = %t, %v", asked, err)
	}
	r, err = other.RequestJobStop(ctx, "/ws", owner.ID)
	must(t, err)
	first := r.StopRequestedAt
	if first.IsZero() || r.Settled() {
		t.Fatalf("job after a stop request = %+v", r)
	}
	if r, err = other.RequestJobStop(ctx, "/ws", owner.ID); err != nil || !r.StopRequestedAt.Equal(first) {
		t.Fatalf("a repeated request changed the record: %+v, %v", r, err)
	}
	if asked, err = owner.StopRequested(ctx); err != nil || !asked {
		t.Fatalf("StopRequested = %t, %v", asked, err)
	}

	code := 143
	must(t, owner.Settle(ctx, JobSettlement{State: JobStopped, ExitCode: &code, OutputBytes: 12, OutputIncomplete: true}))
	if err = owner.Settle(ctx, JobSettlement{State: JobExited}); !errors.Is(err, ErrJobSettled) {
		t.Fatalf("second settlement: %v", err)
	}
	if err = owner.Started(ctx, 1); !errors.Is(err, ErrJobSettled) {
		t.Fatalf("start after settlement: %v", err)
	}
	if err = owner.Settle(ctx, JobSettlement{State: JobRunning}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("settlement without an ending: %v", err)
	}
	must(t, owner.Close())
	r = job(t, other, owner.ID)
	if r.State != JobStopped || !r.Settled() || r.ExitCode == nil || *r.ExitCode != 143 || r.OutputBytes != 12 || !r.OutputIncomplete || r.EndedAt.IsZero() {
		t.Fatalf("settled job = %+v", r)
	}
	// A request after the ending changes nothing.
	if r, err = other.RequestJobStop(ctx, "/ws", owner.ID); err != nil || !r.StopRequestedAt.Equal(first) || r.State != JobStopped {
		t.Fatalf("request after the ending: %+v, %v", r, err)
	}
	if s.Failed() || other.Failed() {
		t.Fatal("a refusal failed the store")
	}
}

func TestJobWithoutOwnerIsNotLive(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	owner, err := s.AcceptJob(ctx, jobRequest("/ws"))
	must(t, err)
	must(t, owner.Started(ctx, 7))
	if r := job(t, s, owner.ID); !r.Live {
		t.Fatalf("owned job = %+v", r)
	}
	// The owner goes away without a settlement, as a killed process would.
	must(t, owner.Close())
	r := job(t, s, owner.ID)
	if r.Live || r.Settled() || r.State != JobRunning || r.ExitCode != nil || !r.EndedAt.IsZero() {
		t.Fatalf("job without an owner = %+v", r)
	}
	list, err := s.Jobs(ctx, "/ws")
	if err != nil || len(list) != 1 || list[0].Live {
		t.Fatalf("Jobs = %+v, %v", list, err)
	}
}

func TestJobsBelongToTheirWorkspace(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	ids := []string{strings.Repeat("a", idLen), "aaaa" + strings.Repeat("b", idLen-4), strings.Repeat("c", idLen)}
	next := 0
	s.newID = func() string { next++; return ids[next-1] }
	for _, ws := range []string{"/ws", "/ws", "/other"} {
		owner, err := s.AcceptJob(ctx, jobRequest(ws))
		must(t, err)
		must(t, owner.Settle(ctx, JobSettlement{State: JobLaunchFailed}))
		must(t, owner.Close())
	}
	list, err := s.Jobs(ctx, "/ws")
	if err != nil || len(list) != 2 || list[0].ID != ids[1] || list[1].ID != ids[0] {
		t.Fatalf("Jobs = %+v, %v (want newest first)", list, err)
	}
	for id, want := range map[string]error{
		"aaaa":   ErrJobAmbiguous,
		"aaaab":  nil,
		"aaa":    ErrJobNotFound, // shorter than a prefix may be
		ids[2]:   ErrJobNotFound, // another workspace's job
		"zzzz":   ErrJobNotFound,
		"../etc": ErrJobNotFound,
	} {
		if _, err := s.Job(ctx, "/ws", id); !errors.Is(err, want) {
			t.Errorf("Job(%q): %v, want %v", id, err, want)
		}
	}
	if _, err := s.AcceptJob(ctx, JobRequest{Workspace: "/ws"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("incomplete job: %v", err)
	}
}

func TestVersionSevenStoreMigratesWithoutJobs(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:7])
	must(t, err)
	conv, run := strings.Repeat("c", idLen), strings.Repeat("1", idLen)
	execAll(t, old.db,
		stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1, NULL)", []any{conv, bind("/ws").Endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 1, 3, 'completed')", []any{run, conv}},
		stmt{"INSERT INTO messages VALUES (?, 1, ?, 'user', 'task', 1)", []any{conv, run}},
		stmt{"INSERT INTO messages VALUES (?, 2, ?, 'assistant', 'done', 3)", []any{conv, run}},
	)
	closeStore(t, old)
	dump := columnDump(t, dir, "conversations", "runs", "messages")
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) || v != latestVersion {
		t.Fatalf("version = %d", v)
	}
	if after := dump(); after != before {
		t.Fatalf("migration changed data:\nbefore %s\nafter  %s", before, after)
	}
	list, err := s.Jobs(ctx, "/ws")
	if err != nil || len(list) != 0 {
		t.Fatalf("Jobs of a migrated store = %+v, %v", list, err)
	}
	owner, err := s.AcceptJob(ctx, jobRequest("/ws"))
	must(t, err)
	must(t, owner.Close())
	if turns, err := s.Show(ctx, "/ws", conv); err != nil || len(turns) != 1 {
		t.Fatalf("migrated conversation = %+v, %v", turns, err)
	}
}

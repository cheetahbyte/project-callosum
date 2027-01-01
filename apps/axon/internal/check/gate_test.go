package check

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

type gateEvents []core.Event

func (r *gateEvents) Emit(e core.Event) { *r = append(*r, e) }

type gateFixture struct {
	t          *testing.T
	repo, root string
	g          *Gate
	events     *gateEvents
}

func newGateFixture(t *testing.T, command string) *gateFixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AXON_HOME", t.TempDir())
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "--allow-empty", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	if command != "" {
		if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("Check: `"+command+"`\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	events := &gateEvents{}
	return &gateFixture{t: t, repo: repo, root: root, events: events, g: NewGate(Options{Root: root, Sink: events})}
}
func (f *gateFixture) plan(steps ...string) {
	f.t.Helper()
	path := filepath.Join(f.repo, "docs/plans/p.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("### Task 1: one\n"+strings.Join(steps, "\n")+"\n"), 0600); err != nil {
		f.t.Fatal(err)
	}
}
func (f *gateFixture) begin() { f.g.Begin(context.Background(), f.repo)() }
func (f *gateFixture) ran(text string, out core.Outcome) {
	f.g.Launched(core.Launch{Command: text, Dir: f.repo, Origin: core.OriginMain})(out)
}
func (f *gateFixture) changed(rel, content string) {
	f.t.Helper()
	path := filepath.Join(f.repo, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		f.t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		f.t.Fatal(err)
	}
	f.g.Changed(resolved)
}
func (f *gateFixture) finish() Inject {
	return f.g.Finish(context.Background(), core.ToolEnv{Cwd: f.repo}, nil)
}
func task(cmd string, ticked bool) string {
	box := " "
	if ticked {
		box = "x"
	}
	return fmt.Sprintf("- [%s] Run `%s`. Expected: passes", box, cmd)
}
func (f *gateFixture) startCount() int {
	n := 0
	for _, e := range *f.events {
		if e.Kind == core.EvCheckStart {
			n++
		}
	}
	return n
}

type sinkFunc func(core.Event)

func (f sinkFunc) Emit(e core.Event) { f(e) }
func TestRecordSavedBeforeEvent(t *testing.T) {
	f := newGateFixture(t, "")
	log := session.Create(t.TempDir(), f.repo, "")
	f.g.o.Log = log
	count := 0
	f.g.o.Sink = sinkFunc(func(e core.Event) {
		if e.Kind != core.EvRunRecord {
			return
		}
		count++
		data, err := os.ReadFile(log.Path())
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		var entry session.Entry
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
			t.Fatal(err)
		}
		var record core.RunRecord
		if entry.Kind != session.KindRunRecord || json.Unmarshal(entry.Record, &record) != nil || !reflect.DeepEqual(&record, e.Record) {
			t.Fatalf("entry %+v event %+v", entry, e.Record)
		}
	})
	f.begin()
	f.changed("a", "x")
	f.finish()
	if count != 1 {
		t.Fatalf("events %d", count)
	}
}
func TestRecordEventSentWhenSaveFails(t *testing.T) {
	f := newGateFixture(t, "")
	log := session.Create(t.TempDir(), f.repo, "")
	if err := log.Append(session.Entry{Kind: session.KindInjected, Text: "before"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(log.Path()); err != nil {
		t.Fatal(err)
	}
	f.g.o.Log = log
	var events []core.Event
	f.g.o.Sink = sinkFunc(func(e core.Event) { events = append(events, e) })
	f.begin()
	f.changed("a", "x")
	f.finish()
	if len(events) != 2 || events[0].Kind != core.EvNotice || !strings.HasPrefix(events[0].Text, "Could not save the run record: ") || events[1].Kind != core.EvRunRecord {
		t.Fatalf("events %+v", events)
	}
}

func TestStepNamingCheckStillAdvisedWhenCheckWillNotRun(t *testing.T) {
	for _, mode := range []string{"no check", "declined"} {
		t.Run(mode, func(t *testing.T) {
			f := newGateFixture(t, "")
			if mode == "declined" {
				if err := os.WriteFile(filepath.Join(f.repo, "AGENTS.md"), []byte("Check: `true`\n"), 0600); err != nil {
					t.Fatal(err)
				}
				f.g.declined = true
			}
			f.plan(task("true", false))
			f.begin()
			f.plan(task("true", true))
			in := f.finish()
			if !strings.Contains(in.Text, "Run `true`. Expected: passes") || !strings.Contains(in.Text, "no matching command") {
				t.Fatalf("missing advisory: %q", in.Text)
			}
		})
	}
}

func TestStepsClassifiedBeforeCheckRuns(t *testing.T) {
	f := newGateFixture(t, "true")
	f.plan(task("go vet ./x", false))
	f.begin()
	f.plan(task("go vet ./x", true))
	in := f.finish()
	if !strings.Contains(in.Text, "no matching command") || f.startCount() != 0 || f.g.Record() != nil || !f.g.Pending() {
		t.Fatalf("inject %+v record %+v", in, f.g.Record())
	}
}
func TestCheckNamedStepsWaitForTheGatesRun(t *testing.T) {
	f := newGateFixture(t, "true")
	f.plan(task("true", false))
	f.begin()
	f.plan(task("true", true))
	if in := f.finish(); in.Text != "" {
		t.Fatal(in)
	}
	r := f.g.Record()
	if r == nil || r.Check.Result != "passed" || len(r.Steps) != 1 || r.Steps[0].State != "verified" || r.Steps[0].Command == nil || r.Steps[0].Command.Text != "true" || r.Steps[0].Command.Origin != "gate" {
		t.Fatalf("record %+v", r)
	}
}
func TestAdvisoryListsStepsLackingEvidence(t *testing.T) {
	for _, tc := range []struct{ count, size, omitted int }{{25, 0, 6}, {5, 3000, 3}} {
		f := newGateFixture(t, "true")
		open := []string{task("true", false)}
		done := []string{task("true", true)}
		for i := 1; i <= tc.count; i++ {
			cmd := fmt.Sprintf("cmd%d%s", i, strings.Repeat("x", tc.size))
			open = append(open, task(cmd, false))
			done = append(done, task(cmd, true))
		}
		f.plan(open...)
		f.begin()
		f.plan(done...)
		in := f.finish()
		if len(in.Text) > 8192 || !strings.Contains(in.Text, task("true", true)[6:]) || !strings.HasSuffix(in.Text, fmt.Sprintf("(%d more steps not listed.)", tc.omitted)) || f.startCount() != 0 {
			t.Fatalf("length %d text %q", len(in.Text), in.Text)
		}
	}
}
func TestAdvisoryIsQueuedOncePerWork(t *testing.T) {
	f := newGateFixture(t, "true")
	f.plan(task("x", false))
	f.begin()
	f.plan(task("x", true))
	if f.finish().Text == "" {
		t.Fatal("no advisory")
	}
	if f.finish().Text != "" {
		t.Fatal("second advisory")
	}
	r := f.g.Record()
	if r == nil || r.Advisory != "queued" || r.Steps[0].State != "no matching command" {
		t.Fatalf("record %+v", r)
	}
}
func TestAdvisoryUsesNoAttempt(t *testing.T) {
	f := newGateFixture(t, "false")
	f.g.o.Settings.MaxAttempts = 1
	f.plan(task("x", false))
	f.begin()
	f.plan(task("x", true))
	if f.finish().Text == "" || f.g.Record() != nil {
		t.Fatal("advisory missing")
	}
	f.finish()
	r := f.g.Record()
	if r == nil || r.Check.Result != "failed" || r.Check.FailedAttempts != 1 {
		t.Fatalf("record %+v", r)
	}
}
func TestExhaustedOpenStepsWriteRecordWithoutAdvisory(t *testing.T) {
	f := newGateFixture(t, "true")
	f.g.o.Settings.MaxAttempts = 1
	f.plan(task("x", false), "- [ ] open")
	f.begin()
	f.plan(task("x", true), "- [ ] open")
	if f.finish().Text != "" {
		t.Fatal("unexpected injection")
	}
	r := f.g.Record()
	if r == nil || r.Check.Result != "waiting" || r.Advisory != "none" || len(r.OpenSteps) != 1 || r.OpenSteps[0] != "docs/plans/p.md · Task 1: one · open" {
		t.Fatalf("record %+v", r)
	}
}
func TestAdvisoryMilestones(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		f := newGateFixture(t, "true")
		f.plan(task("x", false))
		f.begin()
		f.plan(task("x", true))
		in := f.finish()
		if in.Expired == nil || in.Expired() || in.Delivered == nil {
			t.Fatal("bad callbacks")
		}
		if delivered {
			in.Delivered()
		}
		f.finish()
		want := "queued"
		if delivered {
			want = "delivered"
		}
		if r := f.g.Record(); r == nil || r.Advisory != want || !in.Expired() {
			t.Fatalf("record %+v", r)
		}
	}
}

type testUser func(context.Context, core.Prompt) (core.Reply, error)

func (f testUser) Ask(ctx context.Context, p core.Prompt) (core.Reply, error) { return f(ctx, p) }
func TestRecordWrittenOnceForEveryResultAfterChange(t *testing.T) {
	for _, result := range []string{"passed", "failed", "waiting", "none", "declined", "not-approved", "cancelled"} {
		t.Run(result, func(t *testing.T) {
			cmd := "true"
			if result == "failed" {
				cmd = "false"
			}
			if result == "none" || result == "declined" || result == "not-approved" || result == "cancelled" {
				cmd = ""
			}
			f := newGateFixture(t, cmd)
			f.g.o.Settings.MaxAttempts = 1
			if result == "waiting" {
				f.plan("- [ ] open", "- [ ] other")
			}
			if result == "declined" || result == "not-approved" || result == "cancelled" {
				if err := os.WriteFile(filepath.Join(f.repo, "AGENTS.md"), []byte("Check: `true`\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			f.begin()
			if result == "waiting" {
				f.plan("- [ ] open", "- [x] other")
			}
			f.changed("a", "changed")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			env := core.ToolEnv{Cwd: f.repo}
			if result == "declined" {
				env.User = testUser(func(context.Context, core.Prompt) (core.Reply, error) { return core.Reply{Selected: []int{2}}, nil })
			}
			if result == "cancelled" {
				env.User = testUser(func(context.Context, core.Prompt) (core.Reply, error) {
					cancel()
					return core.Reply{}, context.Canceled
				})
			}
			f.g.Finish(ctx, env, nil)
			r := f.g.Record()
			if r == nil || r.Check.Result != result {
				t.Fatalf("record %+v", r)
			}
			if got := f.finish(); got.Text != "" || f.g.Record() != r {
				t.Fatal("record changed after end")
			}
		})
	}
}
func TestNoRecordWhenUnchangedOrCancelledEarly(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		f := newGateFixture(t, "")
		f.begin()
		ctx := context.Background()
		if cancelled {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			cancel()
		}
		f.g.Finish(ctx, core.ToolEnv{Cwd: f.repo}, nil)
		want := "unchanged"
		if cancelled {
			want = "cancelled"
		}
		if f.g.Last().Result != want || f.g.Record() != nil {
			t.Fatalf("last %+v record %+v", f.g.Last(), f.g.Record())
		}
	}
	f := newGateFixture(t, "")
	if err := os.WriteFile(filepath.Join(f.repo, ".gitignore"), []byte("docs/evidence/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-am", "ignore")
	cmd.Dir = f.repo
	if out, err := exec.Command("git", "-C", f.repo, "add", ".gitignore").CombinedOutput(); err != nil {
		t.Fatalf("add %v %s", err, out)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit %v %s", err, out)
	}
	f.begin()
	f.changed("docs/evidence/a.txt", "x")
	f.finish()
	if f.g.Last().Result != "unchanged" || f.g.Record() != nil {
		t.Fatalf("last %+v", f.g.Last())
	}
}
func TestDeferredGateKeepsWorkWithoutRecord(t *testing.T) {
	f := newGateFixture(t, "true")
	running := 1
	f.g.o.Running = func() int { return running }
	f.plan(task("make", false))
	f.begin()
	f.plan(task("make", true))
	f.ran("make", core.Outcome{Kind: "exit"})
	if f.finish().Text != "" || f.g.Record() != nil || !f.g.Pending() || f.g.Last().FailedAttempts != 0 {
		t.Fatal("deferred gate ended")
	}
	running = 0
	f.finish()
	if r := f.g.Record(); r == nil || len(r.Steps) != 1 || r.Steps[0].State != "verified" {
		t.Fatalf("record %+v", r)
	}
}
func TestRecordUsesCanonicalRepositoryForPlanExemption(t *testing.T) {
	f := newGateFixture(t, "true")
	f.plan(task("make", false))
	f.begin()
	f.ran("make", core.Outcome{Kind: core.OutcomeExit})
	f.plan(task("make", true))
	f.g.Changed(filepath.Join(f.repo, "docs/plans/p.md"))
	link := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(f.repo, link); err != nil {
		t.Fatal(err)
	}
	in := f.g.Finish(context.Background(), core.ToolEnv{Cwd: link}, nil)
	if in.Text != "" {
		t.Fatalf("unexpected advisory: %s", in.Text)
	}
	r := f.g.Record()
	if r == nil || len(r.Steps) != 1 || r.Steps[0].State != "verified" {
		t.Fatalf("record %+v", r)
	}
}

func TestRecordFingerprints(t *testing.T) {
	for _, cmd := range []string{"touch after.txt", "false"} {
		f := newGateFixture(t, cmd)
		f.g.o.Settings.MaxAttempts = 1
		f.begin()
		f.changed("a", "x")
		before := Fingerprint(context.Background(), f.repo)
		f.finish()
		r := f.g.Record()
		if r == nil || r.Tree != before.Print {
			t.Fatalf("record %+v", r)
		}
		if cmd == "false" && r.TreeAfter != nil || cmd != "false" && (r.TreeAfter == nil || *r.TreeAfter == r.Tree) {
			t.Fatalf("record %+v", r)
		}
	}
	f := newGateFixture(t, "")
	dir := t.TempDir()
	f.g.Begin(context.Background(), dir)()
	path := filepath.Join(dir, "a")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	f.g.Finish(context.Background(), core.ToolEnv{Cwd: dir}, []string{path})
	if r := f.g.Record(); r == nil || r.Tree != "" {
		t.Fatalf("record %+v", r)
	}
}
func TestNoQualifyingSectionGivesNoStepsAndNoMessage(t *testing.T) {
	f := newGateFixture(t, "")
	f.begin()
	f.changed("x", "x")
	if f.finish().Text != "" || len(f.g.Record().Steps) != 0 {
		t.Fatal("unexpected steps")
	}
	a := newGateFixture(t, "")
	b := newGateFixture(t, "")
	a.begin()
	b.plan(task("x", true))
	if in := a.g.Finish(context.Background(), core.ToolEnv{Cwd: b.repo}, nil); in.Text != "" || a.g.Record() == nil || len(a.g.Record().Steps) != 0 {
		t.Fatalf("inject %+v record %+v", in, a.g.Record())
	}
}

func TestCaptureAdvisoryDoesNotRequestACommand(t *testing.T) {
	f := newGateFixture(t, "")
	f.plan("- [ ] Capture `docs/evidence/{light,dark}.png`.")
	f.begin()
	f.plan("- [x] Capture `docs/evidence/{light,dark}.png`.")
	got := f.finish().Text
	if !strings.Contains(got, "unsupported pattern") || !strings.Contains(got, "regenerate each capture") || strings.Contains(got, "Run each command") {
		t.Fatalf("capture advisory: %q", got)
	}
}

func TestCheckInSubdirectoryCannotSupplyRootEvidence(t *testing.T) {
	f := newGateFixture(t, "true")
	dir := filepath.Join(f.repo, "sub")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f.plan(task("true", false))
	f.begin()
	f.plan(task("true", true))
	in := f.g.Finish(context.Background(), core.ToolEnv{Cwd: dir}, nil)
	if !strings.Contains(in.Text, "repository root") || f.startCount() != 0 {
		t.Fatalf("subdirectory check suppressed advisory: %q", in.Text)
	}
}

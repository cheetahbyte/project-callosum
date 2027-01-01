package check

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

var exit0 = &core.Outcome{Kind: "exit", Code: 0}

func ran(dir string, seq int, text string, out *core.Outcome, settleSeq int) Observed {
	o := Observed{Seq: seq, Launch: core.Launch{Command: text, Dir: dir, Origin: "main"}}
	if out != nil {
		o.Settled = true
		o.Outcome = *out
		o.SettleSeq = settleSeq
	}
	return o
}
func step(kind, arg string) PlanStep {
	return PlanStep{Plan: "docs/plans/p.md", Task: "Task", Text: "step", Kind: kind, Arg: arg}
}
func repoDir(t *testing.T) string {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func classify(t *testing.T, s PlanStep, ev Evidence, repo string) core.RecordStep {
	t.Helper()
	r := Classify([]PlanStep{s}, ev, repo, []string{"docs/plans/p.md"})
	if len(r) != 1 {
		t.Fatalf("got %v", r)
	}
	return r[0]
}
func TestPassesStepVerified(t *testing.T) {
	repo := repoDir(t)
	r := classify(t, step("passes", "go test ./..."), Evidence{Commands: []Observed{ran(repo, 1, "go test ./...", exit0, 2)}}, repo)
	if r.State != "verified" || r.Command == nil || r.Command.Text != "go test ./..." || r.Command.Outcome == nil || *r.Command.Outcome != *exit0 {
		t.Fatal(r)
	}
}
func TestPassesStepStillRunning(t *testing.T) {
	repo := repoDir(t)
	r := classify(t, step("passes", "x"), Evidence{Commands: []Observed{ran(repo, 1, "x", nil, 0)}}, repo)
	if r.State != "still running" || r.Command == nil || r.Command.Outcome != nil {
		t.Fatal(r)
	}
}
func TestPassesStepFailedOutcomes(t *testing.T) {
	repo := repoDir(t)
	for _, o := range []core.Outcome{{Kind: "exit", Code: 1}, {Kind: "signal"}, {Kind: "timeout"}, {Kind: "cancelled"}, {Kind: "unknown"}} {
		r := classify(t, step("passes", "x"), Evidence{Commands: []Observed{ran(repo, 1, "x", exit0, 2), ran(repo, 3, "x", &o, 4)}, Changes: map[string]FileChanged{filepath.Join(repo, "a"): {Seq: 5}}}, repo)
		if r.State != "failed" {
			t.Fatal(o, r)
		}
	}
}
func TestPassesStepStaleWhenChangedWhileRunning(t *testing.T) {
	repo := repoDir(t)
	r := classify(t, step("passes", "x"), Evidence{Commands: []Observed{ran(repo, 1, "x", exit0, 3)}, Changes: map[string]FileChanged{filepath.Join(repo, "main.go"): {Seq: 2}}}, repo)
	if r.State != "stale" {
		t.Fatalf("state = %q, want stale", r.State)
	}
}

func TestPassesStepStaleAfterQualifyingChange(t *testing.T) {
	repo := repoDir(t)
	for _, tc := range []struct {
		seq  int
		want string
	}{{3, "stale"}, {1, "verified"}} {
		r := classify(t, step("passes", "x"), Evidence{Commands: []Observed{ran(repo, 1, "x", exit0, 2)}, Changes: map[string]FileChanged{filepath.Join(repo, "main.go"): {Seq: tc.seq}}}, repo)
		if r.State != tc.want {
			t.Fatal(r)
		}
	}
}
func TestPassesStepWithoutMatchNamesHint(t *testing.T) {
	repo := repoDir(t)
	r := classify(t, step("passes", "go test ./..."), Evidence{Commands: []Observed{ran(repo, 1, "cd x && go test ./...", exit0, 2), ran(repo, 3, "go test ./... 2>&1", exit0, 4)}}, repo)
	if r.State != "no matching command" || r.Hint != "go test ./... 2>&1" {
		t.Fatal(r)
	}
}
func TestMatchIsExactCommandLine(t *testing.T) {
	repo := repoDir(t)
	for _, x := range []string{"echo 'bun test'", "bun test:e2e", "cd apps/server && bun test", "CI=1 bun test", "bun test 2>&1"} {
		r := classify(t, step("passes", "bun test"), Evidence{Commands: []Observed{ran(repo, 1, x, exit0, 2)}}, repo)
		if r.State != "no matching command" {
			t.Fatal(x, r)
		}
	}
	for _, x := range []string{"bun test", "cd apps/server && bun test"} {
		r := classify(t, step("passes", x), Evidence{Commands: []Observed{ran(repo, 1, x, exit0, 2)}}, repo)
		if r.State != "verified" {
			t.Fatal(r)
		}
	}
}
func TestPrefixedCommandCountsAsEvidence(t *testing.T) {
	repo := repoDir(t)
	o := ran(repo, 1, "x", exit0, 2)
	o.Launch.Prefix = "trs"
	r := classify(t, step("passes", "x"), Evidence{Commands: []Observed{o}}, repo)
	if r.State != "verified" || r.Command.Prefix != "trs" {
		t.Fatal(r)
	}
}
func TestPlanAndEvidenceChangesDoNotQualify(t *testing.T) {
	repo := repoDir(t)
	dir := filepath.Join(repo, "docs/evidence")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ev := Evidence{Commands: []Observed{ran(repo, 1, "x", exit0, 2)}, Changes: map[string]FileChanged{filepath.Join(repo, "docs/plans/p.md"): {Seq: 3}, filepath.Join(dir, "a.txt"): {Seq: 4}}}
	if r := classify(t, step("passes", "x"), ev, repo); r.State != "verified" {
		t.Fatal(r)
	}
	ev.Changes[filepath.Join(repo, "CHANGELOG.md")] = FileChanged{Seq: 5}
	if r := classify(t, step("passes", "x"), ev, repo); r.State != "stale" {
		t.Fatal(r)
	}
	delete(ev.Changes, filepath.Join(repo, "CHANGELOG.md"))
	src := filepath.Join(repo, "src.go")
	if err := os.WriteFile(src, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(dir, "link"))
	if err != nil {
		t.Fatal(err)
	}
	ev.Changes[resolved] = FileChanged{Seq: 5}
	if r := classify(t, step("passes", "x"), ev, repo); r.State != "stale" {
		t.Fatal(r)
	}
}
func TestDocumentationAndEvidenceLookalikeChangesQualify(t *testing.T) {
	repo := repoDir(t)
	for _, path := range []string{"docs/README.md", "docs/evidence-old/x"} {
		t.Run(path, func(t *testing.T) {
			ev := Evidence{Commands: []Observed{ran(repo, 1, "x", exit0, 3)}, Changes: map[string]FileChanged{filepath.Join(repo, path): {Seq: 2}}}
			if got := classify(t, step("passes", "x"), ev, repo); got.State != "stale" {
				t.Fatalf("state = %q, want stale", got.State)
			}
		})
	}
}

func TestStepsNamingSameCommandShareEvidence(t *testing.T) {
	repo := repoDir(t)
	o := ran(repo, 1, "make", exit0, 2)
	r := Classify([]PlanStep{step("passes", "make"), step("passes", "make")}, Evidence{Commands: []Observed{o}}, repo, nil)
	if len(r) != 2 || r[0].State != "verified" || r[1].State != "verified" || !reflect.DeepEqual(r[0].Command, r[1].Command) {
		t.Fatal(r)
	}
}
func TestFailsStepVerifiedByLatestFailure(t *testing.T) {
	repo := repoDir(t)
	a, b := core.Outcome{Kind: "exit", Code: 2}, core.Outcome{Kind: "exit", Code: 3}
	r := classify(t, step("fails", "x"), Evidence{Commands: []Observed{ran(repo, 1, "x", &a, 2), ran(repo, 3, "x", &b, 4), ran(repo, 5, "x", exit0, 6)}, Changes: map[string]FileChanged{filepath.Join(repo, "a"): {Seq: 7}}}, repo)
	if r.State != "verified" || r.Command == nil || r.Command.Outcome == nil || *r.Command.Outcome != b {
		t.Fatal(r)
	}
}
func TestFailsStepWithoutFailure(t *testing.T) {
	repo := repoDir(t)
	for _, o := range []core.Outcome{*exit0, {Kind: "exit", Code: 126}, {Kind: "exit", Code: 127}, {Kind: "signal"}} {
		r := classify(t, step("fails", "x"), Evidence{Commands: []Observed{ran(repo, 1, "x", &o, 2)}}, repo)
		if r.State != "no matching failure" {
			t.Fatal(o, r)
		}
	}
}
func TestIncompleteFailsStepWithKeptSuccess(t *testing.T) {
	repo := repoDir(t)
	r := classify(t, step("fails", "x"), Evidence{Incomplete: true, Commands: []Observed{ran(repo, 1, "x", exit0, 2)}}, repo)
	if r.State != "evidence incomplete" {
		t.Fatalf("state = %q, want evidence incomplete", r.State)
	}
}

func TestIncompleteEvidenceWithoutKeptMatch(t *testing.T) {
	repo := repoDir(t)
	for _, kind := range []string{"passes", "fails"} {
		r := classify(t, step(kind, "x"), Evidence{Incomplete: true}, repo)
		if r.State != "evidence incomplete" {
			t.Fatal(r)
		}
	}
	r := classify(t, step("passes", "x"), Evidence{Incomplete: true, Commands: []Observed{ran(repo, 1, "x", exit0, 2)}}, repo)
	if r.State != "verified" {
		t.Fatal(r)
	}
}
func artifact(t *testing.T, repo string, content string) string {
	t.Helper()
	dir := filepath.Join(repo, "docs/evidence")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "v.txt")
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func mtime(t *testing.T, p string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}
func TestCutCommandNeverMatches(t *testing.T) {
	repo := repoDir(t)
	o := ran(repo, 1, "make", exit0, 2)
	o.Cut = true
	for _, kind := range []string{"passes", "fails"} {
		r := classify(t, step(kind, "make"), Evidence{Commands: []Observed{o}}, repo)
		if r.State == "verified" || r.Command != nil {
			t.Fatalf("cut command counted as evidence: %+v", r)
		}
	}
}

func TestEvidenceDirectorySymlinkInsideRepositoryIsNotExempt(t *testing.T) {
	repo := repoDir(t)
	source := filepath.Join(repo, "internal")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(source, "main.go")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(repo, "docs")
	if err := os.MkdirAll(docs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../internal", filepath.Join(docs, "evidence")); err != nil {
		t.Fatal(err)
	}
	ev := Evidence{Started: time.Now().Add(-time.Hour), Commands: []Observed{ran(repo, 1, "x", exit0, 3)}, Changes: map[string]FileChanged{path: {Seq: 2}}}
	if got := classify(t, step("passes", "x"), ev, repo); got.State != "stale" {
		t.Errorf("run state = %q, want stale", got.State)
	}
	if got := classify(t, step("capture", "docs/evidence/main.go"), ev, repo); got.State != "missing" || got.Reason != "docs/evidence must be a real directory, not a file or symlink" {
		t.Errorf("capture = %+v", got)
	}
}

func TestCapturePresent(t *testing.T) {
	repo := repoDir(t)
	p := artifact(t, repo, "x")
	start := time.Now().Truncate(time.Second)
	mtime(t, p, start.Add(500*time.Millisecond))
	r := classify(t, step("capture", "docs/evidence/v.txt"), Evidence{Started: start, Changes: map[string]FileChanged{filepath.Join(repo, "a"): {Time: start}}}, repo)
	if r.State != "present" {
		t.Fatal(r)
	}
}
func TestCaptureStale(t *testing.T) {
	repo := repoDir(t)
	p := artifact(t, repo, "x")
	start := time.Now().Truncate(time.Second)
	for _, tc := range []struct {
		mt, change time.Time
		want       string
	}{{start.Add(-2 * time.Second), start, "stale"}, {start, start.Add(2 * time.Second), "stale"}, {start.Add(500 * time.Millisecond), start, "present"}} {
		mtime(t, p, tc.mt)
		r := classify(t, step("capture", "docs/evidence/v.txt"), Evidence{Started: start, Changes: map[string]FileChanged{filepath.Join(repo, "a"): {Time: tc.change}}}, repo)
		if r.State != tc.want {
			t.Fatal(r)
		}
	}
}
func TestCaptureMissingReasons(t *testing.T) {
	repo := repoDir(t)
	dir := filepath.Join(repo, "docs/evidence")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := step("capture", "docs/evidence/v.txt")
	ev := Evidence{Started: time.Now().Add(-time.Hour)}
	check := func(want string) {
		t.Helper()
		r := classify(t, s, ev, repo)
		if r.State != "missing" || r.Reason != want {
			t.Fatal(r)
		}
	}
	check(`not found: "docs/evidence/v.txt"`)
	p := artifact(t, repo, "")
	check("empty")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	check("not a regular file")
	target := filepath.Join(repo, "a.txt")
	if err := os.WriteFile(target, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	s.Arg = "docs/evidence/out"
	check("outside docs/evidence")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	s.Arg = "docs/evidence/v.txt"
	check("docs/evidence must be a real directory, not a file or symlink")
}

func TestRunRequiresRepositoryRoot(t *testing.T) {
	repo := repoDir(t)
	for _, dir := range []string{repoDir(t), filepath.Join(repo, "sub"), ""} {
		for _, kind := range []string{KindPasses, KindFails} {
			out := *exit0
			if kind == KindFails {
				out.Code = 1
			}
			other := ran(dir, 3, "make", &out, 4)
			got := classify(t, step(kind, "make"), Evidence{Commands: []Observed{other}}, repo)
			if got.State == StateVerified || got.Command != nil || !strings.Contains(got.Reason, "repository root") {
				t.Errorf("wrong directory %q: %+v", dir, got)
			}
			local := ran(repo, 1, "make", &out, 2)
			got = classify(t, step(kind, "make"), Evidence{Commands: []Observed{local, other}}, repo)
			if got.State != StateVerified || got.Command.Dir != repo {
				t.Errorf("wrong directory displaced local match: %+v", got)
			}
		}
	}
}

func TestLaunchDirectoryResolvedBeforeSymlinkRetarget(t *testing.T) {
	repo, other := repoDir(t), repoDir(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	g := evidenceGate(t)
	g.Launched(core.Launch{Command: "test", Dir: link})(*exit0)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{repo: StateVerified, other: StateNoCommand} {
		if got := classify(t, step(KindPasses, "test"), g.evidence(), dir); got.State != want {
			t.Errorf("%s: %+v", dir, got)
		}
	}
}

func TestStaleEvidenceNamesWorktreeChange(t *testing.T) {
	repo := repoDir(t)
	now := time.Now().Truncate(time.Second)
	mtime(t, artifact(t, repo, "content"), now)
	ev := Evidence{Started: now, Commands: []Observed{ran(repo, 1, "make", exit0, 2)}, Changes: map[string]FileChanged{repo + "-other/config": {Seq: 5, Time: now.Add(time.Minute)}}}
	steps := []PlanStep{step(KindPasses, "make"), step(KindCapture, "docs/evidence/v.txt")}
	for _, s := range steps {
		if got := classify(t, s, ev, repo); lacksEvidence(got) {
			t.Errorf("external edit invalidated %+v", got)
		}
	}
	ev.Changes[filepath.Join(repo, "src/main.go")] = FileChanged{Seq: 3, Time: now.Add(time.Second)}
	for _, s := range steps {
		if got := classify(t, s, ev, repo); got.State != StateStale || !strings.Contains(got.Reason, "src/main.go") {
			t.Errorf("missing invalidating edit: %+v", got)
		}
	}
}

func TestCapturePatternExplainsLiteralPaths(t *testing.T) {
	repo := repoDir(t)
	for _, arg := range []string{"docs/evidence/{light,dark}.png", "docs/evidence/*.png"} {
		got := classify(t, step(KindCapture, arg), Evidence{}, repo)
		if got.State != StateMissing || !strings.Contains(got.Reason, "one literal path") || !strings.Contains(got.Reason, arg) {
			t.Errorf("capture: %+v", got)
		}
	}
}

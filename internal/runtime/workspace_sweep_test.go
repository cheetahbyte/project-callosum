package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

type cleanupFixture struct {
	t            *testing.T
	source, data string
	seams        runtime.Seams
	now          time.Time
	proof        workspace.SquashLookup
	lookups      atomic.Int32
}

func newCleanup(t *testing.T) *cleanupFixture {
	t.Helper()
	f := &cleanupFixture{t: t, now: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	f.seams.Now = func() time.Time { return f.now }
	f.seams.SquashProof = func(ctx context.Context, q workspace.SquashQuery) ([]workspace.SquashProof, error) {
		f.lookups.Add(1)
		if f.proof == nil {
			return nil, errors.New("unexpected provider request")
		}
		return f.proof(ctx, q)
	}
	_, f.source, f.data = host(t, runtime.Seams{})
	commitFixture(t, f.source)
	return f
}

func (f *cleanupFixture) at(dir string) *runtime.Runtime {
	return runtime.New(runtime.Options{DataDir: f.data, Workspace: dir, Seams: f.seams})
}

func (f *cleanupFixture) create(branch string) string {
	f.t.Helper()
	view, err := f.at(f.source).CreateNamedWorkspace(f.t.Context(), "", branch)
	if err != nil || !view.Managed {
		f.t.Fatalf("created = %+v, %v", view, err)
	}
	return view.Path
}

func (f *cleanupFixture) commit(dir, name string) string {
	f.t.Helper()
	f.write(filepath.Join(dir, name), name+"\n")
	fixtureGit(f.t, dir, "add", name)
	fixtureGit(f.t, dir, "commit", "-q", "-m", name)
	return fixtureGit(f.t, dir, "rev-parse", "HEAD")
}

func (f *cleanupFixture) write(path, content string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *cleanupFixture) merged(branch string) string {
	f.t.Helper()
	path := f.create(branch)
	f.commit(path, branch+".txt")
	fixtureGit(f.t, f.source, "merge", "-q", "--no-ff", "-m", "merge "+branch, branch)
	return path
}

func (f *cleanupFixture) enable(p runtime.WorkspaceCleanupPolicy) {
	f.t.Helper()
	p.Enabled, p.Target = true, "main"
	if _, err := f.at(f.source).SetWorkspaceCleanup(f.t.Context(), p); err != nil {
		f.t.Fatal(err)
	}
}

func (f *cleanupFixture) sweep() []runtime.WorkspaceRetirement {
	f.t.Helper()
	view, err := runtime.New(runtime.Options{DataDir: f.data, Seams: f.seams}).SweepWorkspaces(f.t.Context())
	if err != nil || len(view.Failures) != 0 {
		f.t.Fatalf("sweep = %+v, %v", view, err)
	}
	return view.Retirements
}

func (f *cleanupFixture) due() []runtime.WorkspaceRetirement {
	f.t.Helper()
	if got := f.sweep(); len(got) != 0 {
		f.t.Fatalf("retired without a grace period: %+v", got)
	}
	f.now = f.now.Add(runtime.DefaultCleanupGrace)
	return f.sweep()
}

func (f *cleanupFixture) item(path string) runtime.WorkspaceCleanupItem {
	f.t.Helper()
	return cleanupItem(f.t, f.at(f.source), path)
}

func (f *cleanupFixture) wantDeadline(path string, at time.Time) {
	f.t.Helper()
	if got := f.item(path); !got.Eligible || got.RetireAt == nil || !got.RetireAt.Equal(at) {
		f.t.Fatalf("checkout = %+v, want retirement at %s", got, at)
	}
}

func (f *cleanupFixture) wantKept(path, code string) {
	f.t.Helper()
	got := f.item(path)
	if got.Eligible || got.RetireAt != nil || !cleanupBlocked(got.Blockers, code) {
		f.t.Fatalf("checkout = %+v, want it kept for %s", got, code)
	}
}

func (f *cleanupFixture) branch(name string) string {
	return fixtureGit(f.t, f.source, "for-each-ref", "--format=%(objectname)", "refs/heads/"+name)
}

func present(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // A path of the fixture.
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func onlyRetirement(t *testing.T, got []runtime.WorkspaceRetirement, state string) runtime.WorkspaceRetirement {
	t.Helper()
	if len(got) != 1 || got[0].State != state {
		t.Fatalf("retirements = %+v, want one %s", got, state)
	}
	return got[0]
}

func stepsOf(r runtime.WorkspaceRetirement) string {
	var out []string
	for _, step := range r.Steps {
		out = append(out, step.Name+" "+step.Outcome)
	}
	return strings.Join(out, ", ")
}

func TestCleanupIsOffUntilEnabled(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.sweep()
	f.now = f.now.Add(1000 * time.Hour)
	if got := f.sweep(); len(got) != 0 || !present(path) || f.item(path).Eligible {
		t.Fatalf("cleanup acted without a policy: %+v", got)
	}
}

func TestSweepRetiresOnlyMergedWorkAtItsDeadline(t *testing.T) {
	for _, deleteBranch := range []bool{true, false} {
		t.Run(map[bool]string{true: "with branch", false: "branch kept"}[deleteBranch], func(t *testing.T) {
			f := newCleanup(t)
			finished, open, unused := f.merged("done"), f.create("open"), f.create("unused")
			f.commit(open, "open.txt")
			gateway := done(t)
			_, chat := lifeComplete(t, f.at(finished), runtime.Request{Prompt: "Finish it", Model: gateway.model()})
			tip := f.branch("done")
			f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: deleteBranch})
			start := f.now
			f.sweep()
			f.wantDeadline(finished, start.Add(24*time.Hour))
			f.wantKept(open, "not_merged")
			f.wantKept(unused, "unused_branch")

			f.now = start.Add(24*time.Hour - time.Nanosecond)
			if got := f.sweep(); len(got) != 0 || !present(finished) {
				t.Fatalf("retired before the deadline: %+v", got)
			}
			f.now = start.Add(24 * time.Hour)
			r := onlyRetirement(t, f.sweep(), "retired")
			if r.Path != finished || r.Branch != "done" || r.Tip != tip || r.Target != "main" || !r.StartedAt.Equal(f.now) || present(finished) {
				t.Fatalf("retirement = %+v", r)
			}
			if content(t, filepath.Join(r.RecoveryPath, "done.txt")) != "done.txt\n" || fixtureGit(t, r.RecoveryPath, "rev-parse", "HEAD") != tip {
				t.Fatal("the checkout was not preserved")
			}
			if left := f.branch("done"); (left == "") != deleteBranch {
				t.Fatalf("branch = %q, delete %v", left, deleteBranch)
			}
			if !present(open) || !present(unused) || f.branch("open") == "" || f.branch("unused") == "" {
				t.Fatal("unfinished work was touched")
			}

			view, err := f.at(finished).ReadWorkspaceCleanup(t.Context())
			if err != nil || len(view.Retirements) != 1 || view.Retirements[0].ID != r.ID {
				t.Fatalf("saved outcome = %+v, %v", view.Retirements, err)
			}
			conversation, err := f.at(finished).ReadConversation(t.Context(), chat.ConversationID)
			if err != nil || len(conversation.Turns) != 1 {
				t.Fatalf("saved chat = %+v, %v", conversation, err)
			}
			for _, from := range []string{f.source, finished} {
				threads, readErr := f.at(from).ReadThreads(t.Context())
				if readErr != nil || !slices.ContainsFunc(threads.Threads, func(item runtime.ThreadItem) bool {
					return item.ID == chat.ConversationID && item.Workspace == finished
				}) {
					t.Fatalf("threads from %s = %+v, %v", from, threads, readErr)
				}
			}
			overview, err := f.at(f.source).ReadProjectOverview(t.Context(), runtime.OverviewOptions{})
			if err != nil || len(overview.Sessions) != 1 || overview.Sessions[0].Checkout.Unavailable == "" ||
				slices.ContainsFunc(overview.Workspaces, func(c runtime.ProjectCheckout) bool { return c.Path == r.RecoveryPath }) {
				t.Fatalf("overview = %+v, %v", overview, err)
			}
			requests := len(gateway.requests())
			if _, err = f.at(finished).Run(t.Context(), runtime.Request{Prompt: "More", Conversation: chat.ConversationID, Model: gateway.model()}, func(runtime.Event) {}); !errors.Is(err, runtime.ErrWorkspaceRetired) {
				t.Fatalf("new work in the retired checkout: %v", err)
			}
			if release, err := f.at(finished).HoldWorkspace(t.Context()); !errors.Is(err, runtime.ErrWorkspaceRetired) {
				t.Fatalf("terminal in the retired checkout: %v, %v", release != nil, err)
			}
			if len(gateway.requests()) != requests {
				t.Fatal("refused work reached the model")
			}
		})
	}
}

func TestKeepCancelsAndReleaseRestartsTheCountdown(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	f.sweep()
	f.now = f.now.Add(23 * time.Hour)
	if err := f.at(f.source).KeepWorkspace(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(1000 * time.Hour)
	if got := f.sweep(); len(got) != 0 || !f.item(path).Kept {
		t.Fatalf("a kept checkout was retired: %+v", got)
	}
	f.wantKept(path, "kept")
	if err := f.at(f.source).ReleaseWorkspace(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	f.sweep()
	f.wantDeadline(path, f.now.Add(24*time.Hour))
	if err := f.at(f.source).KeepWorkspace(t.Context(), f.source); !errors.Is(err, runtime.ErrWorkspaceNotManaged) {
		t.Fatalf("kept the primary checkout: %v", err)
	}
}

func TestChangesRestartTheGracePeriod(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(f *cleanupFixture, path string) (undo func())
		blocked string
	}{
		"untracked file": {func(f *cleanupFixture, path string) func() {
			file := filepath.Join(path, "notes.txt")
			f.write(file, "notes")
			return func() { _ = os.Remove(file) }
		}, "untracked_files"},
		"ignored file": {func(f *cleanupFixture, path string) func() {
			f.write(filepath.Join(f.source, ".git", "info", "exclude"), "*.log\n")
			file := filepath.Join(path, "build.log")
			f.write(file, "log")
			return func() { _ = os.Remove(file) }
		}, "ignored_files"},
		"new tip": {func(f *cleanupFixture, path string) func() {
			f.commit(path, "more.txt")
			return func() { fixtureGit(f.t, f.source, "merge", "-q", "--no-ff", "-m", "again", "feature") }
		}, "not_merged"},
		"replaced directory": {func(f *cleanupFixture, path string) func() {
			if err := os.Rename(path, path+".old"); err != nil {
				f.t.Fatal(err)
			}
			if err := os.CopyFS(path, os.DirFS(path+".old")); err != nil {
				f.t.Fatal(err)
			}
			return func() {
				if err := errors.Join(os.RemoveAll(path), os.Rename(path+".old", path)); err != nil {
					f.t.Fatal(err)
				}
			}
		}, "ownership_unknown"},
		"open terminal": {func(f *cleanupFixture, path string) func() {
			release, err := f.at(path).HoldWorkspace(f.t.Context())
			if err != nil {
				f.t.Fatal(err)
			}
			return release
		}, "last_check"},
		"terminal in a subdirectory": {func(f *cleanupFixture, path string) func() {
			sub := filepath.Join(path, "sub")
			if err := os.Mkdir(sub, 0o700); err != nil {
				f.t.Fatal(err)
			}
			release, err := f.at(sub).HoldWorkspace(f.t.Context())
			if err != nil {
				f.t.Fatal(err)
			}
			return release
		}, "last_check"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCleanup(t)
			path := f.merged("feature")
			f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
			f.sweep()
			undo := tc.change(f, path)
			f.now = f.now.Add(48 * time.Hour)
			if got := f.sweep(); len(got) != 0 || !present(path) || f.branch("feature") == "" {
				t.Fatalf("retired: %+v", got)
			}
			f.wantKept(path, tc.blocked)
			undo()
			if got := f.sweep(); len(got) != 0 {
				t.Fatalf("no fresh grace period: %+v", got)
			}
			f.wantDeadline(path, f.now.Add(24*time.Hour))
		})
	}
}

func TestWorkBetweenSweepsRestartsTheGracePeriod(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	f.sweep()
	lifeComplete(t, f.at(path), runtime.Request{Prompt: "Look again", Model: done(t).model()})
	f.now = f.now.Add(24 * time.Hour)
	if got := f.sweep(); len(got) != 0 {
		t.Fatalf("retired in spite of new work: %+v", got)
	}
	f.wantDeadline(path, f.now.Add(24*time.Hour))

	f.enable(runtime.WorkspaceCleanupPolicy{Grace: time.Hour})
	f.now = f.now.Add(24 * time.Hour)
	if got := f.sweep(); len(got) != 0 {
		t.Fatalf("a changed policy kept the old countdown: %+v", got)
	}
	f.wantDeadline(path, f.now.Add(time.Hour))
}

func TestAVisitToAnotherCommitRestartsTheGracePeriod(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	f.sweep()
	fixtureGit(t, path, "switch", "-q", "--detach", "main")
	fixtureGit(t, path, "switch", "-q", "feature")
	f.now = f.now.Add(24 * time.Hour)
	if got := f.sweep(); len(got) != 0 {
		t.Fatalf("retired in spite of a visit: %+v", got)
	}
	f.wantDeadline(path, f.now.Add(24*time.Hour))
}

func TestAnActiveRunKeepsItsCheckout(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	f.sweep()
	g := lifeNewGate()
	run := lifeStart(t, f.at(path), runtime.Request{Prompt: lifeHold, Model: newScripted(t, lifeStep(g)).model()}, g)
	f.now = f.now.Add(48 * time.Hour)
	if got := f.sweep(); len(got) != 0 || !present(path) {
		t.Fatalf("retired under a live run: %+v", got)
	}
	f.wantKept(path, "in_use")
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
}

func TestLateChangesSurviveRetirement(t *testing.T) {
	t.Run("file", func(t *testing.T) {
		f := newCleanup(t)
		path := f.merged("feature")
		f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
		f.seams.Barrier = func(name string) {
			if name == "retire-before-move" {
				f.write(filepath.Join(path, "late.txt"), "exact \x01 bytes")
			}
		}
		r := onlyRetirement(t, f.due(), "partial")
		if content(t, filepath.Join(r.RecoveryPath, "late.txt")) != "exact \x01 bytes" || f.branch("feature") != r.Tip || stepsOf(r) != "checkout done, branch kept" {
			t.Fatalf("retirement = %+v", r)
		}
	})
	t.Run("branch", func(t *testing.T) {
		f := newCleanup(t)
		f.merged("feature")
		f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
		var tip string
		f.seams.Barrier = func(name string) {
			if name == "branch-before-delete" {
				tip = fixtureGit(t, f.source, "commit-tree", "-p", "feature", "-m", "late", "feature^{tree}")
				fixtureGit(t, f.source, "update-ref", "refs/heads/feature", tip)
			}
		}
		r := onlyRetirement(t, f.due(), "partial")
		if tip == "" || f.branch("feature") != tip || stepsOf(r) != "checkout done, branch kept" {
			t.Fatalf("retirement = %+v, branch %s, want %s", r, f.branch("feature"), tip)
		}
	})
}

func TestNewWorkDuringRetirementIsRefused(t *testing.T) {
	for _, step := range []string{"retirement-recorded", "retire-after-move"} {
		t.Run(step, func(t *testing.T) {
			f := newCleanup(t)
			path := f.merged("feature")
			f.enable(runtime.WorkspaceCleanupPolicy{})
			gateway := done(t)
			var refused error
			f.seams.Barrier = func(name string) {
				if name == step {
					_, refused = reopen(f.data, path).Run(t.Context(), runtime.Request{Prompt: "Start", Model: gateway.model()}, func(runtime.Event) {})
				}
			}
			onlyRetirement(t, f.due(), "retired")
			if refused == nil || len(gateway.requests()) != 0 {
				t.Fatalf("work started during the retirement: %v", refused)
			}
		})
	}
}

func TestAnInterruptedRetirementIsSettledWithoutReplay(t *testing.T) {
	for step, want := range map[string]struct{ state, steps string }{
		"retirement-recorded":          {"abandoned", "checkout kept"},
		"retire-before-move":           {"abandoned", "checkout kept"},
		"retire-after-move":            {"partial", "checkout done, branch kept"},
		"retirement-checkout-recorded": {"partial", "checkout done, branch kept"},
		"branch-before-delete":         {"partial", "checkout done, branch kept"},
	} {
		t.Run(step, func(t *testing.T) {
			f := newCleanup(t)
			path := f.merged("feature")
			tip := f.branch("feature")
			f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
			f.sweep()
			f.now = f.now.Add(24 * time.Hour)
			f.seams.Barrier = func(name string) {
				if name == step {
					panic("crash")
				}
			}
			func() {
				defer func() {
					if recover() == nil {
						t.Error("the retirement was not interrupted")
					}
				}()
				f.sweep()
			}()
			f.seams.Barrier = nil
			r := onlyRetirement(t, f.sweep(), want.state)
			if stepsOf(r) != want.steps || f.branch("feature") != tip {
				t.Fatalf("settled = %+v, branch %q", r, f.branch("feature"))
			}
			if want.state == "abandoned" {
				f.wantDeadline(path, f.now.Add(24*time.Hour))
				return
			}
			f.now = f.now.Add(48 * time.Hour)
			if got := f.sweep(); len(got) != 0 || f.branch("feature") != tip {
				t.Fatalf("the settled retirement was replayed: %+v", got)
			}
			if err := f.at(f.source).RestoreWorkspace(t.Context(), r.ID); err != nil || !present(filepath.Join(path, "feature.txt")) {
				t.Fatalf("restore: %v", err)
			}
		})
	}
}

func TestCancellationDuringRetirementKeepsTheBranch(t *testing.T) {
	f := newCleanup(t)
	f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
	f.sweep()
	f.now = f.now.Add(24 * time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.seams.Barrier = func(name string) {
		if name == "retire-after-move" {
			cancel()
		}
	}
	view, err := f.at(f.source).SweepWorkspaces(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	r := onlyRetirement(t, view.Retirements, "partial")
	if stepsOf(r) != "checkout done, branch kept" || f.branch("feature") == "" || !present(r.RecoveryPath) {
		t.Fatalf("retirement = %+v", r)
	}
}

func TestDisablingDuringRetirementKeepsTheBranch(t *testing.T) {
	f := newCleanup(t)
	f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
	f.seams.Barrier = func(name string) {
		if name == "retire-after-move" {
			if _, err := reopen(f.data, f.source).SetWorkspaceCleanup(t.Context(), runtime.WorkspaceCleanupPolicy{}); err != nil {
				t.Error(err)
			}
		}
	}
	if r := onlyRetirement(t, f.due(), "partial"); f.branch("feature") != r.Tip {
		t.Fatalf("retirement = %+v", r)
	}
}

func TestRestoredWorkspaceTakesWorkAndIsKept(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true})
	r := onlyRetirement(t, f.due(), "retired")
	if err := f.at(path).RestoreWorkspace(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	if fixtureGit(t, path, "symbolic-ref", "--short", "HEAD") != "feature" || f.branch("feature") != r.Tip || !f.item(path).Kept {
		t.Fatalf("restored checkout = %+v", f.item(path))
	}
	lifeComplete(t, f.at(path), runtime.Request{Prompt: "Continue", Model: done(t).model()})
	f.now = f.now.Add(1000 * time.Hour)
	f.sweep()
	if !present(path) {
		t.Fatal("the restored checkout was retired again")
	}
	if err := f.at(path).RestoreWorkspace(t.Context(), r.ID); err == nil {
		t.Fatal("restored twice")
	}
	if err := f.at(path).RestoreWorkspace(t.Context(), "unknown"); !errors.Is(err, runtime.ErrRetirementNotFound) {
		t.Fatalf("unknown retirement: %v", err)
	}
}

func TestSquashMergeNeedsExactProof(t *testing.T) {
	const repository = "github.com/acme/widgets"
	type squash struct{ tip, commit, stray string }
	setup := func(t *testing.T, github bool) (*cleanupFixture, string, squash) {
		t.Helper()
		f := newCleanup(t)
		fixtureGit(t, f.source, "remote", "add", "origin", "https://github.com/acme/widgets.git")
		path := f.create("feature")
		s := squash{tip: f.commit(path, "feature.txt")}
		s.stray = fixtureGit(t, f.source, "commit-tree", "-m", "stray", "main^{tree}")
		fixtureGit(t, f.source, "merge", "-q", "--squash", "feature")
		fixtureGit(t, f.source, "commit", "-q", "-m", "feature (#1)")
		s.commit = fixtureGit(t, f.source, "rev-parse", "HEAD")
		f.enable(runtime.WorkspaceCleanupPolicy{DeleteBranch: true, GitHub: github})
		return f, path, s
	}
	exact := func(s squash) workspace.SquashProof {
		return workspace.SquashProof{Squashed: true, Head: s.tip, BaseRepository: repository, BaseBranch: "main", MergeCommit: s.commit}
	}

	t.Run("exact", func(t *testing.T) {
		f, path, s := setup(t, true)
		f.proof = func(_ context.Context, q workspace.SquashQuery) ([]workspace.SquashProof, error) {
			if q != (workspace.SquashQuery{Repository: repository, Branch: "main", Head: s.tip}) {
				t.Errorf("query = %+v", q)
			}
			return []workspace.SquashProof{exact(s)}, nil
		}
		f.sweep()
		asked := f.lookups.Load()
		f.wantDeadline(path, f.now.Add(24*time.Hour))
		if got := f.item(path).Merge; got.Evidence != "squash" || got.Commit != s.commit || f.lookups.Load() != asked {
			t.Fatalf("merge = %+v after %d reads of the provider", got, f.lookups.Load()-asked)
		}
		f.now = f.now.Add(24 * time.Hour)
		if r := onlyRetirement(t, f.sweep(), "retired"); r.Evidence != "squash" || f.branch("feature") != "" {
			t.Fatalf("retirement = %+v", r)
		}
	})
	t.Run("unused branch at the merged head", func(t *testing.T) {
		f, _, s := setup(t, true)
		f.proof = func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
			return []workspace.SquashProof{exact(s)}, nil
		}
		view, err := f.at(f.source).CreateNamedWorkspace(t.Context(), s.tip, "unused")
		if err != nil {
			t.Fatal(err)
		}
		onlyRetirement(t, f.due(), "retired")
		if f.wantKept(view.Path, "unused_branch"); !present(view.Path) || f.branch("unused") == "" {
			t.Fatal("the unused branch was retired")
		}
	})
	t.Run("withdrawn before the host retires", func(t *testing.T) {
		f, path, s := setup(t, true)
		f.enable(runtime.WorkspaceCleanupPolicy{GitHub: true, Grace: 3 * time.Minute})
		f.proof = func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
			if f.lookups.Load() == 1 {
				return []workspace.SquashProof{exact(s)}, nil
			}
			return nil, errors.New("offline")
		}
		f.seams.Sleep = func(_ context.Context, d time.Duration) { f.now = f.now.Add(d) }
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		passes := 0
		_ = f.at("").ServeWorkspaceCleanup(ctx, func(view runtime.WorkspaceSweepView, err error) {
			passes++
			if err != nil || len(view.Failures)+len(view.Retirements) != 0 {
				t.Errorf("pass %d = %+v, %v", passes, view, err)
			}
			if passes == 4 {
				cancel()
			}
		})
		if f.lookups.Load() != 2 || !present(path) {
			t.Fatalf("provider requests = %d, checkout present = %v", f.lookups.Load(), present(path))
		}
	})
	t.Run("unmanaged checkout", func(t *testing.T) {
		f, path, _ := setup(t, true)
		manual := filepath.Join(t.TempDir(), "manual")
		fixtureGit(t, f.source, "worktree", "add", "-q", "-b", "manual", "--", manual, "main~1")
		f.commit(manual, "manual.txt")
		if err := f.at(f.source).KeepWorkspace(t.Context(), path); err != nil {
			t.Fatal(err)
		}
		if got := f.due(); len(got) != 0 || f.lookups.Load() != 0 || !present(manual) {
			t.Fatalf("retired %+v after %d provider requests", got, f.lookups.Load())
		}
	})
	t.Run("not opted in", func(t *testing.T) {
		f, path, _ := setup(t, false)
		if got := f.due(); len(got) != 0 || f.lookups.Load() != 0 {
			t.Fatalf("retired %+v after %d provider requests", got, f.lookups.Load())
		}
		f.wantKept(path, "squash_unproven")
	})
	t.Run("advanced tip", func(t *testing.T) {
		f, path, s := setup(t, true)
		f.proof = func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
			return []workspace.SquashProof{exact(s)}, nil
		}
		f.sweep()
		fixtureGit(t, path, "commit", "-q", "--allow-empty", "-m", "same tree")
		f.now = f.now.Add(24 * time.Hour)
		if got := f.sweep(); len(got) != 0 || !present(path) {
			t.Fatalf("retired: %+v", got)
		}
		f.wantKept(path, "not_merged")
	})
	t.Run("changed remote", func(t *testing.T) {
		f, path, s := setup(t, true)
		f.proof = func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
			return []workspace.SquashProof{exact(s)}, nil
		}
		f.sweep()
		fixtureGit(t, f.source, "remote", "set-url", "origin", "https://github.com/other/widgets.git")
		f.now = f.now.Add(24 * time.Hour)
		if got := f.sweep(); len(got) != 0 || !present(path) {
			t.Fatalf("retired: %+v", got)
		}
	})
	for name, answer := range map[string]func(squash) ([]workspace.SquashProof, error){
		"unavailable": func(squash) ([]workspace.SquashProof, error) { return nil, errors.New("offline") },
		"other head": func(s squash) ([]workspace.SquashProof, error) {
			p := exact(s)
			p.Head = s.commit
			return []workspace.SquashProof{p}, nil
		},
		"other repository": func(s squash) ([]workspace.SquashProof, error) {
			p := exact(s)
			p.BaseRepository = "github.com/other/widgets"
			return []workspace.SquashProof{p}, nil
		},
		"other branch": func(s squash) ([]workspace.SquashProof, error) {
			p := exact(s)
			p.BaseBranch = "next"
			return []workspace.SquashProof{p}, nil
		},
		"unreachable commit": func(s squash) ([]workspace.SquashProof, error) {
			p := exact(s)
			p.MergeCommit = s.stray
			return []workspace.SquashProof{p}, nil
		},
	} {
		for _, late := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: " at the deadline"}[late], func(t *testing.T) {
				f, path, s := setup(t, true)
				f.proof = func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
					if late && f.lookups.Load() == 1 {
						return []workspace.SquashProof{exact(s)}, nil
					}
					return answer(s)
				}
				if got := f.due(); len(got) != 0 || !present(path) || f.branch("feature") != s.tip {
					t.Fatalf("retired: %+v", got)
				}
				f.wantKept(path, "squash_unproven")
			})
		}
	}
}

func TestCleanupPolicyNeedsAnExistingTarget(t *testing.T) {
	f := newCleanup(t)
	for name, p := range map[string]runtime.WorkspaceCleanupPolicy{
		"no target":      {Enabled: true},
		"missing target": {Enabled: true, Target: "missing"},
		"negative grace": {Enabled: true, Target: "main", Grace: -time.Hour},
		"no github":      {Enabled: true, Target: "main", GitHub: true},
	} {
		if got, err := f.at(f.source).SetWorkspaceCleanup(t.Context(), p); err == nil {
			t.Errorf("%s: saved %+v", name, got)
		}
	}
	if view, err := f.at(f.source).ReadWorkspaceCleanup(t.Context()); err != nil || view.Policy.Enabled {
		t.Fatalf("policy = %+v, %v", view.Policy, err)
	}
	if _, err := f.at(f.source).CreateNamedWorkspace(t.Context(), "", ""); err == nil {
		t.Fatal("created a named workspace without a name")
	}
}

func TestServeWorkspaceCleanupRetiresWithoutAClient(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{Grace: 3 * time.Minute})
	f.seams.Sleep = func(_ context.Context, d time.Duration) { f.now = f.now.Add(d) }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	passes := 0
	err := f.at("").ServeWorkspaceCleanup(ctx, func(view runtime.WorkspaceSweepView, err error) {
		passes++
		if err != nil || len(view.Retirements) > 0 || passes > 10 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || passes != 4 || present(path) {
		t.Fatalf("ended after %d passes with %v; checkout present: %v", passes, err, present(path))
	}
}

func TestRestoreIsRecordedAfterAnInterruption(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	r := onlyRetirement(t, f.due(), "retired")
	fixtureGit(t, f.source, "worktree", "unlock", r.RecoveryPath)
	fixtureGit(t, f.source, "worktree", "move", r.RecoveryPath, path)
	if err := f.at(f.source).RestoreWorkspace(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	lifeComplete(t, f.at(path), runtime.Request{Prompt: "Continue", Model: done(t).model()})
}

func TestProvisioningRunsNoRepositoryHooks(t *testing.T) {
	f := newCleanup(t)
	ran := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(f.source, ".git", "hooks", "post-checkout")
	f.write(hook, "#!/bin/sh\ntouch '"+ran+"'\n")
	if err := os.Chmod(hook, 0o700); err != nil { //nolint:gosec // A hook must be executable to prove that it does not run.
		t.Fatal(err)
	}
	fixtureGit(t, f.source, "config", "hook.probe.event", "post-checkout")
	fixtureGit(t, f.source, "config", "hook.probe.command", "touch '"+ran+"'")
	f.create("feature")
	if present(ran) {
		t.Fatal("a hook ran")
	}
}

func TestARetirementThatCannotFinishCanBeRestored(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	f.sweep()
	f.now = f.now.Add(24 * time.Hour)
	lock := filepath.Join(fixtureGit(t, path, "rev-parse", "--absolute-git-dir"), "HEAD.lock")
	f.seams.Barrier = func(name string) {
		if name == "retire-after-move" {
			f.write(lock, "")
		}
	}
	view, err := f.at(f.source).SweepWorkspaces(t.Context())
	if err != nil || len(view.Failures) != 1 || len(view.Retirements) != 0 {
		t.Fatalf("sweep = %+v, %v", view, err)
	}
	read, err := f.at(path).ReadWorkspaceCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r := onlyRetirement(t, read.Retirements, "retiring")
	if stepsOf(r) != "checkout failed" {
		t.Fatalf("retirement = %+v", r)
	}
	if err = f.at(f.source).RestoreWorkspace(t.Context(), r.ID); err != nil || fixtureGit(t, path, "symbolic-ref", "--short", "HEAD") != "feature" {
		t.Fatalf("restore: %v", err)
	}
}

func TestAMissingRecoveryIsReportedOnce(t *testing.T) {
	f := newCleanup(t)
	f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	f.sweep()
	f.now = f.now.Add(24 * time.Hour)
	f.seams.Barrier = func(name string) {
		if name == "retire-after-move" {
			panic("crash")
		}
	}
	func() {
		defer func() { _ = recover() }()
		f.sweep()
	}()
	f.seams.Barrier = nil
	read, err := f.at(f.source).ReadWorkspaceCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	recovery := onlyRetirement(t, read.Retirements, "retiring").RecoveryPath
	if err = os.Rename(recovery, recovery+".mine"); err != nil {
		t.Fatal(err)
	}
	r := onlyRetirement(t, f.sweep(), "partial")
	if stepsOf(r) != "checkout unknown" || len(f.sweep()) != 0 {
		t.Fatalf("retirement = %+v", r)
	}
	if err = f.at(f.source).RestoreWorkspace(t.Context(), r.ID); err == nil {
		t.Fatal("restored a missing checkout")
	}
	if err = os.Rename(recovery+".mine", recovery); err != nil {
		t.Fatal(err)
	}
	if err = f.at(f.source).RestoreWorkspace(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
}

func TestARunWaitsForACleanupCheck(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	f.enable(runtime.WorkspaceCleanupPolicy{})
	store, err := history.Open(t.Context(), f.data)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	release, err := store.TryRetireCheckout(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	slot, err := localtools.OpenExclusive(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() {
		_ = slot.Close()
		release()
	})
	lifeComplete(t, f.at(path), runtime.Request{Prompt: "Continue", Model: done(t).model()})
}

func TestRetiredChatsAreReadableThroughALink(t *testing.T) {
	f := newCleanup(t)
	path := f.merged("feature")
	_, chat := lifeComplete(t, f.at(path), runtime.Request{Prompt: "Finish it", Model: done(t).model()})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Dir(path), link); err != nil {
		t.Fatal(err)
	}
	f.enable(runtime.WorkspaceCleanupPolicy{})
	onlyRetirement(t, f.due(), "retired")
	if _, err := f.at(filepath.Join(link, filepath.Base(path))).ReadConversation(t.Context(), chat.ConversationID); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupRestartsGraceAfterBriefTerminalOrHostGap(t *testing.T) {
	for _, reason := range []string{"terminal", "host gap"} {
		t.Run(reason, func(t *testing.T) {
			f := newCleanup(t)
			path := f.merged("feature")
			f.enable(runtime.WorkspaceCleanupPolicy{})
			f.sweep()
			if reason == "terminal" {
				release, err := f.at(path).HoldWorkspace(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				release()
				f.now = f.now.Add(time.Minute)
				f.sweep()
			} else {
				f.now = f.now.Add(25 * time.Hour)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				_ = f.at("").ServeWorkspaceCleanup(ctx, func(v runtime.WorkspaceSweepView, err error) {
					cancel()
					if err != nil || len(v.Retirements) > 0 || len(v.Failures) > 0 {
						t.Errorf("unexpected pass: %+v %v", v, err)
					}
				})
			}
			f.wantDeadline(path, f.now.Add(runtime.DefaultCleanupGrace))
		})
	}
}

package workspace_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

type retireFixture struct {
	*repo
	workspace.Retirement
}

func provisionFeature(t *testing.T, r *repo) workspace.Linked {
	t.Helper()
	ws, err := workspace.ProvisionBranch(t.Context(), r.dir, "", filepath.Join(realDir(t), "workspaces"), "feature")
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func retirementOf(t *testing.T, ws workspace.Linked) workspace.Retirement {
	t.Helper()
	return workspace.Retirement{
		Repository: ws.Repository, Path: ws.Path, Recovery: filepath.Join(filepath.Dir(filepath.Dir(ws.Path)), "retired", ws.ID),
		Branch: ws.Created.Branch, Tip: runGit(t, ws.Path, "rev-parse", "HEAD"), Created: ws.Created,
	}
}

func newRetirement(t *testing.T) retireFixture {
	t.Helper()
	r := newRepo(t)
	ws := provisionFeature(t, r)
	commitIn(t, ws.Path, "feature.txt", "feature\n")
	r.git("merge", "-q", "--no-ff", "-m", "merge", "feature")
	return retireFixture{r, retirementOf(t, ws)}
}

func (f retireFixture) retire(t *testing.T) {
	t.Helper()
	if late, err := workspace.RetireCheckout(t.Context(), f.Retirement, nil); err != nil || late != "" {
		t.Fatalf("late = %q, error = %v", late, err)
	}
}

func (f retireFixture) wantPlace(t *testing.T, want string) {
	t.Helper()
	if place, err := workspace.LocateCheckout(t.Context(), f.Retirement); err != nil || place != want {
		t.Fatalf("place = %q, %v; want %q", place, err, want)
	}
}

func (f retireFixture) wantHead(t *testing.T, dir, branch, commit string) {
	t.Helper()
	ref, err := tryGit(t, dir, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil {
		ref = ""
	}
	if head := runGit(t, dir, "rev-parse", "HEAD"); head != commit || ref != branch {
		t.Fatalf("HEAD = %q at %s, want %q at %s", ref, head, branch, commit)
	}
}

func (f retireFixture) wantBranch(t *testing.T, want string) {
	t.Helper()
	if got := f.git("for-each-ref", "--format=%(objectname)", "refs/heads/"+f.Branch); got != want {
		t.Fatalf("branch = %q, want %q", got, want)
	}
}

func (f retireFixture) locked() bool {
	return strings.Contains(f.git("worktree", "list", "--porcelain"), "\nlocked")
}

func at(step string, act func()) func(string) {
	return func(reached string) {
		if reached == step {
			act()
		}
	}
}

func crashAt(t *testing.T, step string, run func(func(string))) {
	t.Helper()
	defer func() {
		if recover() != step {
			t.Fatalf("never reached %s", step)
		}
	}()
	run(func(reached string) {
		if reached == step {
			panic(step)
		}
	})
}

func TestCreationProvesOnlyTheProvisionedCheckout(t *testing.T) {
	r := newRepo(t)
	ws := provisionFeature(t, r)
	c := ws.Created
	if c.Token == "" || c.Branch != "feature" || c.Base != ws.Base || !filepath.IsAbs(c.GitDir) || c.Inode == 0 ||
		!strings.HasSuffix(c.BranchStart, "\tbranch: Created from "+ws.Base) || strings.TrimSpace(readFile(t, filepath.Join(c.GitDir, "callosum-managed"))) != c.Token {
		t.Fatalf("creation = %+v", c)
	}
	commitIn(t, ws.Path, "work.txt", "work\n")
	if err := workspace.VerifyCreation(t.Context(), ws.Path, c); err != nil {
		t.Fatal(err)
	}
	if detached := provision(t, r, ""); detached.Created != (workspace.Creation{}) {
		t.Fatalf("a detached workspace claims a branch: %+v", detached.Created)
	}
}

func TestCreationBreaks(t *testing.T) {
	for name, breakIt := range map[string]func(t *testing.T, r *repo, ws workspace.Linked){
		"branch deleted": func(t *testing.T, r *repo, ws workspace.Linked) {
			t.Helper()
			runGit(t, ws.Path, "checkout", "-q", "--detach")
			r.git("branch", "-D", "feature")
		},
		"branch recreated": func(t *testing.T, r *repo, ws workspace.Linked) {
			t.Helper()
			runGit(t, ws.Path, "checkout", "-q", "--detach")
			r.git("branch", "-D", "feature")
			runGit(t, ws.Path, "checkout", "-q", "-b", "feature")
		},
		"branch renamed": func(t *testing.T, r *repo, _ workspace.Linked) {
			t.Helper()
			r.git("branch", "-m", "feature", "other")
		},
		"reflog expired": func(t *testing.T, r *repo, _ workspace.Linked) {
			t.Helper()
			r.git("reflog", "expire", "--expire=all", "refs/heads/feature")
		},
		"directory missing": func(t *testing.T, _ *repo, ws workspace.Linked) {
			t.Helper()
			rename(t, ws.Path, ws.Path+".moved")
		},
		"directory replaced by a copy": func(t *testing.T, _ *repo, ws workspace.Linked) {
			t.Helper()
			rename(t, ws.Path, ws.Path+".moved")
			if err := os.CopyFS(ws.Path, os.DirFS(ws.Path+".moved")); err != nil {
				t.Fatal(err)
			}
		},
		"directory behind a link": func(t *testing.T, _ *repo, ws workspace.Linked) {
			t.Helper()
			rename(t, ws.Path, ws.Path+".moved")
			if err := os.Symlink(ws.Path+".moved", ws.Path); err != nil {
				t.Fatal(err)
			}
		},
		"worktree recreated": func(t *testing.T, r *repo, ws workspace.Linked) {
			t.Helper()
			r.git("worktree", "remove", ws.Path)
			r.git("worktree", "add", "-q", ws.Path, "feature")
		},
		"token replaced": func(t *testing.T, _ *repo, ws workspace.Linked) {
			t.Helper()
			writeFile(t, filepath.Join(ws.Created.GitDir, "callosum-managed"), "other\n")
		},
		"another repository": func(t *testing.T, _ *repo, ws workspace.Linked) {
			t.Helper()
			writeFile(t, filepath.Join(ws.Path, ".git"), "gitdir: "+filepath.Join(newRepo(t).dir, ".git")+"\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			ws := provisionFeature(t, r)
			breakIt(t, r, ws)
			err := workspace.VerifyCreation(t.Context(), ws.Path, ws.Created)
			if !errors.Is(err, workspace.ErrNotManaged) || err.Error() == workspace.ErrNotManaged.Error() {
				t.Fatalf("error = %v, want ErrNotManaged with a reason", err)
			}
		})
	}
	if err := workspace.VerifyCreation(t.Context(), realDir(t), workspace.Creation{}); !errors.Is(err, workspace.ErrNotManaged) {
		t.Fatalf("a zero creation verified: %v", err)
	}
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func TestCreationWithoutProofStillProvisions(t *testing.T) {
	r := newRepo(t)
	r.git("config", "core.logAllRefUpdates", "false")
	ws := provisionFeature(t, r)
	if ws.Created != (workspace.Creation{}) || runGit(t, ws.Path, "symbolic-ref", "--short", "HEAD") != "feature" {
		t.Fatalf("workspace = %+v, want a usable one without proof", ws)
	}
}

func TestInspectFingerprintFollowsOnlyCommitsAndReflogs(t *testing.T) {
	r := newRepo(t)
	path := provisionFeature(t, r).Path
	read := func() string {
		t.Helper()
		got, err := workspace.Fingerprint(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := read()
	writeFile(t, filepath.Join(path, "README.md"), "one\n")
	runGit(t, path, "status")
	inspectCleanup(t, r, nil)
	if read() != first {
		t.Fatal("inspection changed the fingerprint")
	}
	seen := map[string]string{first: "start"}
	for _, step := range []struct {
		name string
		args []string
	}{
		{"commit", []string{"commit", "-q", "--allow-empty", "-m", "work"}},
		{"reset to the start", []string{"reset", "-q", "--hard", "HEAD~1"}},
		{"detach", []string{"checkout", "-q", "--detach"}},
		{"reattach", []string{"checkout", "-q", "feature"}},
	} {
		runGit(t, path, step.args...)
		got := read()
		if before, ok := seen[got]; ok {
			t.Fatalf("%s left the fingerprint of %s", step.name, before)
		}
		seen[got] = step.name
	}
}

func inspectWith(t *testing.T, dir string, o workspace.CleanupOptions) workspace.CleanupReport {
	t.Helper()
	report, err := workspace.InspectCleanupWith(t.Context(), dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestInspectWithAChosenTargetFromTheGitDirectory(t *testing.T) {
	f := newRetirement(t)
	f.git("branch", "release")
	f.git("update-ref", "refs/remotes/origin/main", "main")
	f.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	report := inspectWith(t, f.Repository, workspace.CleanupOptions{Target: "release"})
	if got := checkoutAt(t, report, f.Path); report.Target.Branch != "release" || got.Merge.State != workspace.MergeProven || len(got.Blockers) != 0 {
		t.Errorf("target = %+v, checkout = %+v", report.Target, got)
	}
	if got := checkoutAt(t, report, f.dir); !got.Primary || !hasBlocker(got, workspace.BlockDefaultBranch) || hasBlocker(got, workspace.BlockTargetBranch) {
		t.Errorf("primary = %+v", got)
	}
	if got := checkoutAt(t, inspectWith(t, f.dir, workspace.CleanupOptions{}), f.dir); hasBlocker(got, workspace.BlockDefaultBranch) || !hasBlocker(got, workspace.BlockTargetBranch) {
		t.Errorf("default target = %+v", got)
	}
	for _, target := range []string{"missing", "main~0", "*"} {
		report = inspectWith(t, f.dir, workspace.CleanupOptions{Target: target})
		if got := checkoutAt(t, report, f.Path); report.Target.Branch != "" || !hasBlocker(got, workspace.BlockTargetUnknown) {
			t.Errorf("%s: target = %+v, checkout = %+v", target, report.Target, got)
		}
	}
}

func TestInspectWithAPinnedRepositoryRefusesAnotherRemote(t *testing.T) {
	f := newSquash(t)
	pinned := workspace.GitHubRepository(t.Context(), filepath.Join(f.dir, ".git"), "main")
	if pinned != fixtureRepository {
		t.Fatalf("repository = %q", pinned)
	}
	asked := false
	o := workspace.CleanupOptions{Target: "main", Repository: pinned, Lookup: func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
		asked = true
		return []workspace.SquashProof{f.proof()}, nil
	}}
	if got := checkoutAt(t, inspectWith(t, f.dir, o), f.path); got.Merge.Evidence != workspace.EvidenceSquash {
		t.Fatalf("checkout = %+v", got)
	}
	for _, address := range []string{"git@github.com:fork/project.git", "/local/project"} {
		asked = false
		f.git("remote", "set-url", "origin", address)
		if got := checkoutAt(t, inspectWith(t, f.dir, o), f.path); asked || !hasBlocker(got, workspace.BlockSquashUnproven) {
			t.Errorf("%s: asked = %t, checkout = %+v", address, asked, got)
		}
	}
}

func TestRetireKeepsCheckoutAndCommitRecoverable(t *testing.T) {
	f := newRetirement(t)
	reflog := readFile(t, filepath.Join(f.Repository, "logs", "refs", "heads", "feature"))
	index := readFile(t, filepath.Join(f.Created.GitDir, "index"))
	source := f.snapshot()
	f.retire(t)
	f.wantPlace(t, workspace.PlaceRecovered)
	f.wantHead(t, f.Recovery, "", f.Tip)
	f.wantBranch(t, f.Tip)
	if exists(t, f.Path) || !f.locked() || f.snapshot() != source || readFile(t, filepath.Join(f.Created.GitDir, "index")) != index {
		t.Fatal("retirement left the path, lost the lock or changed the source or index")
	}
	if status := runGit(t, f.Recovery, "status", "--porcelain"); status != "" {
		t.Fatalf("status = %q", status)
	}
	if info, err := os.Stat(filepath.Dir(f.Recovery)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("recovery parent = %v, %v", info, err)
	}
	if got := readFile(t, filepath.Join(f.Created.GitDir, "callosum-branch-reflog")); got != reflog {
		t.Fatalf("saved reflog = %q, want %q", got, reflog)
	}
	for _, c := range inspectCleanup(t, f.repo, nil).Checkouts {
		if !c.Primary {
			t.Fatalf("report lists the retired checkout: %+v", c)
		}
	}
}

func TestRetireSurvivesPruneAndCollectionAfterASquash(t *testing.T) {
	r := newRepo(t)
	ws := provisionFeature(t, r)
	commitIn(t, ws.Path, "feature.txt", "feature\n")
	r.git("merge", "-q", "--squash", "feature")
	r.git("commit", "-q", "-m", "squash")
	squash := r.git("rev-parse", "HEAD")
	f := retireFixture{r, retirementOf(t, ws)}
	f.retire(t)
	if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil); err != nil || deleted || detail == "" {
		t.Fatalf("deleted without a proof: %t, %q, %v", deleted, detail, err)
	}
	f.git("config", "branch.feature.description", "kept")
	f.git("update-ref", "refs/remotes/origin/feature", f.Tip)
	if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", squash, nil); err != nil || !deleted {
		t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
	}
	f.wantBranch(t, "")
	if f.git("rev-parse", "refs/remotes/origin/feature") != f.Tip || f.git("config", "branch.feature.description") != "kept" {
		t.Fatal("a remote reference or the configuration changed")
	}
	f.git("update-ref", "-d", "refs/remotes/origin/feature")
	f.git("worktree", "prune", "--expire=now")
	f.git("reflog", "expire", "--expire=now", "--all")
	f.git("gc", "-q", "--prune=now")
	f.wantHead(t, f.Recovery, "", f.Tip)
	if got := runGit(t, f.Recovery, "show", f.Tip+":feature.txt"); got != "feature" {
		t.Fatalf("committed file = %q", got)
	}
	if log := readFile(t, filepath.Join(f.Created.GitDir, "callosum-branch-reflog")); !strings.HasPrefix(log, f.Created.BranchStart+"\n") {
		t.Fatalf("saved reflog = %q", log)
	}
}

func TestRetirePreservesLateWrites(t *testing.T) {
	for _, step := range []string{"retire-before-move", "retire-after-move", "retire-after-detach"} {
		t.Run(step, func(t *testing.T) {
			f := newRetirement(t)
			open, err := os.OpenFile(filepath.Join(f.Path, "README.md"), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = open.Close() }()
			late, err := workspace.RetireCheckout(t.Context(), f.Retirement, at(step, func() {
				dir := f.Recovery
				if step == "retire-before-move" {
					dir = f.Path
				}
				writeFile(t, filepath.Join(dir, "late.bin"), "late\x00bytes")
				if _, writeErr := open.WriteString("late append\n"); writeErr != nil {
					t.Error(writeErr)
				}
			}))
			if err != nil || !strings.Contains(late, "untracked") || !strings.Contains(late, "unstaged") {
				t.Fatalf("late = %q, error = %v", late, err)
			}
			if _, err = open.WriteString("after retirement\n"); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, filepath.Join(f.Recovery, "late.bin")); got != "late\x00bytes" {
				t.Errorf("late file = %q", got)
			}
			if got := readFile(t, filepath.Join(f.Recovery, "README.md")); got != "one\nlate append\nafter retirement\n" {
				t.Errorf("open file = %q", got)
			}
			f.wantHead(t, f.Recovery, "", f.Tip)
		})
	}
}

func TestRetireReportsAPathRecreatedAfterTheMove(t *testing.T) {
	f := newRetirement(t)
	late, err := workspace.RetireCheckout(t.Context(), f.Retirement, at("retire-after-move", func() {
		if err := os.Mkdir(f.Path, 0o700); err != nil {
			t.Error(err)
		}
		writeFile(t, filepath.Join(f.Path, "late.txt"), "late\n")
	}))
	if err != nil || !strings.Contains(late, f.Path) || readFile(t, filepath.Join(f.Path, "late.txt")) != "late\n" {
		t.Fatalf("late = %q, error = %v", late, err)
	}
	if err = workspace.RestoreCheckout(t.Context(), f.Retirement); err == nil {
		t.Fatal("restore replaced the new directory")
	}
	f.wantPlace(t, workspace.PlaceRecovered)
}

func TestRetireKeepsAnAdvancedBranchAttached(t *testing.T) {
	for _, step := range []string{"retire-before-move", "retire-after-move"} {
		t.Run(step, func(t *testing.T) {
			f := newRetirement(t)
			var tip string
			late, err := workspace.RetireCheckout(t.Context(), f.Retirement, at(step, func() {
				dir := f.Recovery
				if step == "retire-before-move" {
					dir = f.Path
				}
				tip = commitIn(t, dir, "more.txt", "more\n")
			}))
			if err != nil || !strings.Contains(late, tip) {
				t.Fatalf("late = %q, error = %v", late, err)
			}
			f.wantHead(t, f.Recovery, "feature", tip)
			deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil)
			if err != nil || deleted || !strings.Contains(detail, tip) {
				t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
			}
			f.wantBranch(t, tip)
		})
	}
}

func TestRetireRefusesWithoutChangingAnything(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, f *retireFixture){
		"moved tip": func(t *testing.T, f *retireFixture) { t.Helper(); commitIn(t, f.Path, "more.txt", "more\n") },
		"detached":  func(t *testing.T, f *retireFixture) { t.Helper(); runGit(t, f.Path, "checkout", "-q", "--detach") },
		"locked by a user": func(t *testing.T, f *retireFixture) {
			t.Helper()
			f.git("worktree", "lock", "--reason", "mine", f.Path)
		},
		"unproven":          func(t *testing.T, f *retireFixture) { t.Helper(); f.Created.Token = "other" },
		"other repository":  func(t *testing.T, f *retireFixture) { t.Helper(); f.Repository = filepath.Join(newRepo(t).dir, ".git") },
		"inside itself":     func(t *testing.T, f *retireFixture) { t.Helper(); f.Recovery = filepath.Join(f.Path, "retired", "x") },
		"relative recovery": func(t *testing.T, f *retireFixture) { t.Helper(); f.Recovery = "retired" },
		"occupied recovery": func(t *testing.T, f *retireFixture) {
			t.Helper()
			if err := os.MkdirAll(f.Recovery, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"unwritable recovery": func(t *testing.T, f *retireFixture) {
			t.Helper()
			if err := os.Mkdir(filepath.Dir(f.Recovery), 0o500); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRetirement(t)
			change(t, &f)
			before := f.snapshot() + f.git("worktree", "list", "--porcelain")
			if late, err := workspace.RetireCheckout(t.Context(), f.Retirement, nil); err == nil {
				t.Fatalf("retired with late = %q", late)
			}
			if after := f.snapshot() + f.git("worktree", "list", "--porcelain"); after != before || !exists(t, filepath.Join(f.Path, "feature.txt")) {
				t.Fatalf("refusal changed Git:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}

func TestRetirePutsAReplacedDirectoryBack(t *testing.T) {
	f := newRetirement(t)
	_, err := workspace.RetireCheckout(t.Context(), f.Retirement, at("retire-before-move", func() {
		rename(t, f.Path, f.Path+".mine")
		if err := os.Mkdir(f.Path, 0o700); err != nil {
			t.Error(err)
		}
		writeFile(t, filepath.Join(f.Path, "other.txt"), "other\n")
	}))
	if !errors.Is(err, workspace.ErrNotManaged) || exists(t, f.Recovery) || f.locked() {
		t.Fatalf("error = %v, locked = %t", err, f.locked())
	}
	if readFile(t, filepath.Join(f.Path, "other.txt")) != "other\n" || !exists(t, filepath.Join(f.Path+".mine", "feature.txt")) {
		t.Fatal("a directory was lost")
	}
}

func TestRetireCancellation(t *testing.T) {
	t.Run("before the move changes nothing", func(t *testing.T) {
		f := newRetirement(t)
		ctx, cancel := context.WithCancel(t.Context())
		_, err := workspace.RetireCheckout(ctx, f.Retirement, at("retire-before-move", cancel))
		if !errors.Is(err, context.Canceled) || f.locked() {
			t.Fatalf("error = %v, locked = %t", err, f.locked())
		}
		f.wantPlace(t, workspace.PlaceOriginal)
	})
	t.Run("after the move still finishes", func(t *testing.T) {
		f := newRetirement(t)
		ctx, cancel := context.WithCancel(t.Context())
		if late, err := workspace.RetireCheckout(ctx, f.Retirement, at("retire-after-move", cancel)); err != nil || late != "" {
			t.Fatalf("late = %q, error = %v", late, err)
		}
		f.wantHead(t, f.Recovery, "", f.Tip)
	})
	t.Run("before the deletion keeps the branch", func(t *testing.T) {
		f := newRetirement(t)
		f.retire(t)
		ctx, cancel := context.WithCancel(t.Context())
		if deleted, _, err := workspace.RetireBranch(ctx, f.Retirement, "main", "", at("branch-before-delete", cancel)); deleted || !errors.Is(err, context.Canceled) {
			t.Fatalf("deleted = %t, error = %v", deleted, err)
		}
		f.wantBranch(t, f.Tip)
	})
}

func TestRetireCrashBeforeTheMoveCanBeAbandoned(t *testing.T) {
	f := newRetirement(t)
	crashAt(t, "retire-before-move", func(barrier func(string)) {
		_, _ = workspace.RetireCheckout(t.Context(), f.Retirement, barrier)
	})
	f.wantPlace(t, workspace.PlaceOriginal)
	if _, err := workspace.FinishRetirement(t.Context(), f.Retirement); err == nil {
		t.Fatal("finished a checkout that was never moved")
	}
	for range 2 {
		if err := workspace.AbandonRetirement(t.Context(), f.Retirement); err != nil || f.locked() {
			t.Fatalf("error = %v, locked = %t", err, f.locked())
		}
	}
	f.git("worktree", "lock", "--reason", "mine", f.Path)
	if err := workspace.AbandonRetirement(t.Context(), f.Retirement); err != nil || !f.locked() {
		t.Fatalf("error = %v, locked = %t; want the user's lock kept", err, f.locked())
	}
	f.git("worktree", "unlock", f.Path)
	f.retire(t)
}

func TestRetireCrashAfterTheMoveCanBeFinished(t *testing.T) {
	for _, step := range []string{"retire-after-move", "retire-after-detach"} {
		t.Run(step, func(t *testing.T) {
			f := newRetirement(t)
			crashAt(t, step, func(barrier func(string)) {
				_, _ = workspace.RetireCheckout(t.Context(), f.Retirement, barrier)
			})
			f.git("worktree", "prune", "--expire=now")
			f.wantPlace(t, workspace.PlaceRecovered)
			if err := workspace.AbandonRetirement(t.Context(), f.Retirement); err == nil {
				t.Fatal("abandoned a moved checkout")
			}
			for range 2 {
				if late, err := workspace.FinishRetirement(t.Context(), f.Retirement); err != nil || late != "" {
					t.Fatalf("late = %q, error = %v", late, err)
				}
			}
			f.wantHead(t, f.Recovery, "", f.Tip)
			if list := f.git("worktree", "list", "--porcelain"); !strings.Contains(list, "worktree "+f.Recovery+"\n") || !f.locked() {
				t.Fatalf("worktrees:\n%s", list)
			}
		})
	}
}

func TestRetireLocatesAReplacedCheckoutAsUnknown(t *testing.T) {
	f := newRetirement(t)
	rename(t, f.Path, f.Path+".mine")
	if err := os.Mkdir(f.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	f.wantPlace(t, workspace.PlaceUnknown)
}

func TestRetireWorksWithRelativeWorktreeLinks(t *testing.T) {
	r := newRepo(t)
	r.git("config", "worktree.useRelativePaths", "true")
	ws := provisionFeature(t, r)
	if link := readFile(t, filepath.Join(ws.Path, ".git")); filepath.IsAbs(strings.TrimPrefix(link, "gitdir: ")) {
		t.Fatalf("link = %q, want a relative one", link)
	}
	commitIn(t, ws.Path, "feature.txt", "feature\n")
	r.git("merge", "-q", "--ff-only", "feature")
	f := retireFixture{r, retirementOf(t, ws)}
	f.Recovery = filepath.Join(filepath.Dir(f.Path), "deeper", "retired", ws.ID)
	f.retire(t)
	f.wantHead(t, f.Recovery, "", f.Tip)
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err != nil {
		t.Fatal(err)
	}
	f.wantHead(t, f.Path, "feature", f.Tip)
}

func TestRetireBranchDeletesOnlyTheVerifiedReference(t *testing.T) {
	f := newRetirement(t)
	if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil); err != nil || deleted || detail == "" {
		t.Fatalf("deleted the branch of an unretired checkout: %t, %q, %v", deleted, detail, err)
	}
	f.retire(t)
	f.git("branch", "feature-2", "feature")
	if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil); err != nil || !deleted || detail != "" {
		t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
	}
	f.wantBranch(t, "")
	if f.git("rev-parse", "feature-2") != f.Tip {
		t.Fatal("another branch changed")
	}
	if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil); err != nil || deleted || detail == "" {
		t.Fatalf("repeated deletion = %t, %q, %v", deleted, detail, err)
	}
	if late, err := workspace.FinishRetirement(t.Context(), f.Retirement); err != nil || late != "" {
		t.Fatalf("late = %q, error = %v", late, err)
	}
}

func TestRetireBranchKeepsWhatIsStillNeeded(t *testing.T) {
	for name, tc := range map[string]struct {
		target, proof string
		change        func(t *testing.T, f retireFixture)
	}{
		"advanced": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("update-ref", "refs/heads/feature", "main")
		}},
		"recreated at the tip": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("branch", "-D", "feature")
			f.git("branch", "feature", f.Tip)
		}},
		"target no longer contains it": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("reset", "-q", "--hard", "HEAD~1")
		}},
		"is the target":     {target: "feature"},
		"missing target":    {target: "missing"},
		"inexact proof":     {proof: "main"},
		"unknown proof":     {proof: strings.Repeat("a", 40)},
		"unreachable proof": {proof: "unreachable"},
		"default branch": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/feature")
		}},
		"symbolic": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("branch", "alias", "feature")
			f.git("symbolic-ref", "refs/heads/feature", "refs/heads/alias")
		}},
		"checked out elsewhere": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("worktree", "add", "-q", filepath.Join(realDir(t), "other"), "feature")
		}},
		"checked out in a missing directory": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			other := filepath.Join(realDir(t), "other")
			f.git("worktree", "add", "-q", other, "feature")
			rename(t, other, other+".away")
		}},
		"bisected elsewhere": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			other := filepath.Join(realDir(t), "other")
			f.git("worktree", "add", "-q", other, "feature")
			runGit(t, other, "bisect", "start")
			runGit(t, other, "checkout", "-q", "--detach")
		}},
		"rebased elsewhere": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			other := filepath.Join(realDir(t), "other")
			f.git("worktree", "add", "-q", other, "feature")
			if _, err := tryGit(t, other, "rebase", "--force-rebase", "--exec", "false", "HEAD~1"); err == nil {
				t.Fatal("the rebase did not stop")
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRetirement(t)
			f.retire(t)
			if tc.change != nil {
				tc.change(t, f)
			}
			if tc.target == "" {
				tc.target = "main"
			}
			if tc.proof == "unreachable" {
				tc.proof = f.git("commit-tree", "-m", "elsewhere", "main^{tree}")
			}
			before := f.git("for-each-ref")
			deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, tc.target, tc.proof, func(step string) { t.Errorf("reached %s", step) })
			if err != nil || deleted || detail == "" {
				t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
			}
			if after := f.git("for-each-ref"); after != before {
				t.Fatalf("references changed:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}

func TestRetireBranchYieldsToConcurrentChanges(t *testing.T) {
	t.Run("advanced tip", func(t *testing.T) {
		f := newRetirement(t)
		f.retire(t)
		deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", at("branch-before-delete", func() {
			f.git("update-ref", "refs/heads/feature", "main")
		}))
		if err != nil || deleted || detail == "" {
			t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
		}
		f.wantBranch(t, f.git("rev-parse", "main"))
	})
	t.Run("moved target", func(t *testing.T) {
		f := newRetirement(t)
		f.retire(t)
		deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", at("branch-before-delete", func() {
			f.git("reset", "-q", "--hard", "HEAD~1")
		}))
		if err != nil || deleted || detail == "" {
			t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
		}
		f.wantBranch(t, f.Tip)
	})
	t.Run("new user", func(t *testing.T) {
		f := newRetirement(t)
		f.retire(t)
		other := filepath.Join(realDir(t), "other")
		deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", at("branch-before-delete", func() {
			f.git("worktree", "add", "-q", other, "feature")
		}))
		if err != nil || deleted || !strings.Contains(detail, other) {
			t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
		}
		f.wantHead(t, other, "feature", f.Tip)
	})
	t.Run("locked reference", func(t *testing.T) {
		f := newRetirement(t)
		f.retire(t)
		deleted, _, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", at("branch-before-delete", func() {
			writeFile(t, filepath.Join(f.Repository, "refs", "heads", "feature.lock"), "")
		}))
		if err == nil || deleted {
			t.Fatalf("deleted = %t, error = %v", deleted, err)
		}
		f.wantBranch(t, f.Tip)
	})
}

func TestRetireRunsNoHooksOrMonitor(t *testing.T) {
	f := newRetirement(t)
	marker := filepath.Join(realDir(t), "ran")
	script := filepath.Join(f.Repository, "hooks", "reference-transaction")
	writeFile(t, script, "#!/bin/sh\ntouch '"+marker+"'\n")
	if err := os.Chmod(script, 0o700); err != nil { //nolint:gosec // The fixture hook must be executable to prove it does not run.
		t.Fatal(err)
	}
	f.git("config", "core.fsmonitor", script)
	f.git("config", "hook.a=b.c.event", "reference-transaction")
	f.git("config", "hook.a=b.c.command", "touch '"+marker+"'")
	f.git("config", "hook.unused.command", "true")
	if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	f.retire(t)
	if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil); err != nil || !deleted {
		t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
	}
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err != nil {
		t.Fatal(err)
	}
	if exists(t, marker) {
		t.Fatal("a hook or the file system monitor ran")
	}
	f.git("update-ref", "refs/heads/control", "main")
	if !exists(t, marker) {
		t.Fatal("the fixture hooks never run")
	}
}

func TestRestoreReturnsTheCheckout(t *testing.T) {
	for name, tc := range map[string]struct {
		change       func(t *testing.T, f retireFixture)
		branch, head string
	}{
		"branch kept": {branch: "feature"},
		"branch deleted": {branch: "feature", change: func(t *testing.T, f retireFixture) {
			t.Helper()
			if deleted, detail, err := workspace.RetireBranch(t.Context(), f.Retirement, "main", "", nil); err != nil || !deleted {
				t.Fatalf("deleted = %t, %q, %v", deleted, detail, err)
			}
		}},
		"branch advanced": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("update-ref", "refs/heads/feature", "main")
		}},
		"branch used elsewhere": {change: func(t *testing.T, f retireFixture) {
			t.Helper()
			f.git("worktree", "add", "-q", filepath.Join(realDir(t), "other"), "feature")
		}},
		"commit made in recovery": {head: "new", change: func(t *testing.T, f retireFixture) {
			t.Helper()
			commitIn(t, f.Recovery, "more.txt", "more\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRetirement(t)
			f.retire(t)
			if tc.change != nil {
				tc.change(t, f)
			}
			writeFile(t, filepath.Join(f.Recovery, "late.txt"), "late\n")
			head := f.Tip
			if tc.head != "" {
				head = runGit(t, f.Recovery, "rev-parse", "HEAD")
			}
			if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err != nil {
				t.Fatal(err)
			}
			f.wantHead(t, f.Path, tc.branch, head)
			if exists(t, f.Recovery) || f.locked() || readFile(t, filepath.Join(f.Path, "late.txt")) != "late\n" {
				t.Fatal("the restore is incomplete")
			}
			if status := runGit(t, f.Path, "status", "--porcelain"); status != "?? late.txt" {
				t.Fatalf("status = %q", status)
			}
			if list := f.git("worktree", "list", "--porcelain"); !strings.Contains(list, "worktree "+f.Path+"\n") {
				t.Fatalf("worktrees:\n%s", list)
			}
			if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err == nil {
				t.Fatal("restored over the checkout in use")
			}
		})
	}
}

func TestRestoreContinuesAfterAnInterruptedMove(t *testing.T) {
	f := newRetirement(t)
	f.retire(t)
	rename(t, f.Recovery, f.Path)
	f.wantPlace(t, workspace.PlaceOriginal)
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err != nil {
		t.Fatal(err)
	}
	f.wantHead(t, f.Path, "feature", f.Tip)
	if f.locked() || !strings.Contains(f.git("worktree", "list", "--porcelain"), "worktree "+f.Path+"\n") {
		t.Fatal("the restored checkout is locked or not registered")
	}
}

func TestRestoreRefusesAReplacedRecovery(t *testing.T) {
	f := newRetirement(t)
	f.retire(t)
	rename(t, f.Recovery, f.Recovery+".mine")
	if err := os.Mkdir(f.Recovery, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err == nil || exists(t, f.Path) {
		t.Fatalf("error = %v", err)
	}
}

func TestCreationIsUnprovenWithoutReadableReflogs(t *testing.T) {
	dir := realDir(t)
	runGit(t, dir, "init", "-q", "-b", "main", "--ref-format=reftable")
	r := &repo{t: t, dir: dir}
	r.commit("README.md", "one\n")
	ws := provisionFeature(t, r)
	if ws.Created != (workspace.Creation{}) || !exists(t, filepath.Join(ws.Path, "README.md")) {
		t.Fatalf("workspace = %+v, want a usable one without proof", ws)
	}
	if got, err := workspace.Fingerprint(t.Context(), ws.Path); err == nil {
		t.Fatalf("fingerprint %q ignores the reflogs", got)
	}
}

func TestRestoreWorksWithGitThatCannotUpdateSymbolicReferences(t *testing.T) {
	f := newRetirement(t)
	f.retire(t)
	f.git("branch", "-D", "feature")
	oldGit(t, "symref-update")
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err != nil {
		t.Fatal(err)
	}
	f.wantHead(t, f.Path, "feature", f.Tip)
	if f.locked() {
		t.Fatal("the restored checkout is locked")
	}
}

func TestAFailedReattachmentCanBeRepeated(t *testing.T) {
	f := newRetirement(t)
	f.retire(t)
	lock := filepath.Join(f.Created.GitDir, "HEAD.lock")
	writeFile(t, lock, "")
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err == nil {
		t.Fatal("the failure was not reported")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := workspace.RestoreCheckout(t.Context(), f.Retirement); err != nil {
		t.Fatal(err)
	}
	f.wantHead(t, f.Path, "feature", f.Tip)
}

// oldGit puts a git first on PATH that does not know the update-ref command.
func oldGit(t *testing.T, command string) {
	t.Helper()
	installed, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*'update-ref --stdin'*)\n  input=$(cat; echo .)\n  input=${input%.}\n" +
		"  case \"$input\" in *" + command + "*) echo 'fatal: unknown command: " + command + " HEAD' >&2; exit 128;; esac\n" +
		"  printf '%s' \"$input\" | exec '" + installed + "' \"$@\";;\nesac\nexec '" + installed + "' \"$@\"\n"
	if err = os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // The fixture must be executable.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

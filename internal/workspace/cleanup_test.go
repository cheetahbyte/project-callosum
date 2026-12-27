package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const fixtureRepository = "github.com/example/project"

func linkedBranch(t *testing.T, r *repo, branch string) string {
	t.Helper()
	ws, err := workspace.ProvisionBranch(t.Context(), r.dir, "", filepath.Join(realDir(t), "workspaces"), branch)
	if err != nil {
		t.Fatal(err)
	}
	return ws.Path
}

func commitIn(t *testing.T, dir, name, content string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), content)
	runGit(t, dir, "add", "--", name)
	runGit(t, dir, "commit", "-q", "-m", "change "+name)
	return runGit(t, dir, "rev-parse", "HEAD")
}

func inspectCleanup(t *testing.T, r *repo, lookup workspace.SquashLookup) workspace.CleanupReport {
	t.Helper()
	report, err := workspace.InspectCleanup(t.Context(), r.dir, lookup)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func checkoutAt(t *testing.T, report workspace.CleanupReport, path string) workspace.CleanupCheckout {
	t.Helper()
	for _, c := range report.Checkouts {
		if c.Path == path {
			return c
		}
	}
	t.Fatalf("no checkout %s in %+v", path, report.Checkouts)
	return workspace.CleanupCheckout{}
}

func hasBlocker(c workspace.CleanupCheckout, code string) bool {
	return slices.ContainsFunc(c.Blockers, func(b workspace.CleanupBlocker) bool { return b.Code == code })
}

func TestInspectCleanupSeparatesMergedUnmergedAndUnusedBranches(t *testing.T) {
	r := newRepo(t)
	merged, open, unused := linkedBranch(t, r, "merged"), linkedBranch(t, r, "open"), linkedBranch(t, r, "unused")
	detached := provision(t, r, "").Path
	tip := commitIn(t, merged, "merged.txt", "merged\n")
	commitIn(t, open, "open.txt", "open\n")
	r.git("merge", "-q", "--no-ff", "-m", "merge", "merged")
	before := r.snapshot() + r.git("worktree", "list", "--porcelain")

	report := inspectCleanup(t, r, nil)
	if report.Target.Branch != "main" || report.Target.Commit != r.git("rev-parse", "main") || len(report.Checkouts) != 5 {
		t.Fatalf("report = %+v", report)
	}
	got := checkoutAt(t, report, merged)
	if got.Merge.State != workspace.MergeProven || got.Merge.Evidence != workspace.EvidenceAncestry || got.Tip != tip || got.Branch != "merged" || len(got.Blockers) != 0 {
		t.Errorf("merged = %+v", got)
	}
	if got := checkoutAt(t, report, open); got.Merge.State != workspace.MergeUnproven || !hasBlocker(got, workspace.BlockNotMerged) {
		t.Errorf("open = %+v", got)
	}
	if got := checkoutAt(t, report, unused); got.Merge.State != workspace.MergeUnproven || !hasBlocker(got, workspace.BlockUnusedBranch) {
		t.Errorf("unused = %+v", got)
	}
	if got := checkoutAt(t, report, detached); got.Branch != "" || !hasBlocker(got, workspace.BlockDetached) {
		t.Errorf("detached = %+v", got)
	}
	if got := checkoutAt(t, report, r.dir); !got.Primary || !hasBlocker(got, workspace.BlockPrimary) || !hasBlocker(got, workspace.BlockTargetBranch) {
		t.Errorf("primary = %+v", got)
	}
	if after := r.snapshot() + r.git("worktree", "list", "--porcelain"); after != before {
		t.Errorf("inspection changed Git:\n%s\nwant:\n%s", after, before)
	}
}

func TestInspectCleanupKeepsABranchWithoutItsCreationRecord(t *testing.T) {
	r := newRepo(t)
	path := linkedBranch(t, r, "feature")
	commitIn(t, path, "feature.txt", "feature\n")
	r.git("merge", "-q", "--ff-only", "feature")
	r.git("reflog", "expire", "--expire=all", "refs/heads/feature")
	if got := checkoutAt(t, inspectCleanup(t, r, nil), path); got.Merge.State != workspace.MergeUnknown || !hasBlocker(got, workspace.BlockStartUnknown) {
		t.Errorf("checkout = %+v", got)
	}
}

func TestInspectCleanupIgnoresReplacementObjects(t *testing.T) {
	r := newRepo(t)
	path := linkedBranch(t, r, "feature")
	tip := commitIn(t, path, "feature.txt", "feature\n")
	base := r.git("rev-parse", "main")
	r.commit("main.txt", "main\n")
	forged := r.git("commit-tree", "-p", base, "-p", tip, "-m", "forged", "main^{tree}")
	r.git("replace", "main", forged)
	r.git("merge-base", "--is-ancestor", tip, "main")
	if got := checkoutAt(t, inspectCleanup(t, r, nil), path); !hasBlocker(got, workspace.BlockNotMerged) {
		t.Errorf("a replacement object proved a merge: %+v", got)
	}
}

func TestInspectCleanupReportsWhatACheckoutStillHolds(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, r *repo, path string)
		want   string
	}{
		"staged": {func(t *testing.T, _ *repo, path string) {
			t.Helper()
			writeFile(t, filepath.Join(path, "README.md"), "staged\n")
			runGit(t, path, "add", "README.md")
		}, workspace.BlockStaged},
		"unstaged": {func(t *testing.T, _ *repo, path string) {
			t.Helper()
			writeFile(t, filepath.Join(path, "README.md"), "unstaged\n")
		}, workspace.BlockUnstaged},
		"untracked although hidden by configuration": {func(t *testing.T, r *repo, path string) {
			t.Helper()
			r.git("config", "status.showUntrackedFiles", "no")
			writeFile(t, filepath.Join(path, "notes.txt"), "notes\n")
		}, workspace.BlockUntracked},
		"ignored": {func(t *testing.T, r *repo, path string) {
			t.Helper()
			writeFile(t, filepath.Join(r.dir, ".git", "info", "exclude"), "*.log\n")
			writeFile(t, filepath.Join(path, "run.log"), "log\n")
		}, workspace.BlockIgnored},
		"assume unchanged": {func(t *testing.T, _ *repo, path string) {
			t.Helper()
			runGit(t, path, "update-index", "--assume-unchanged", "README.md")
			writeFile(t, filepath.Join(path, "README.md"), "hidden\n")
		}, workspace.BlockHidden},
		"locked": {func(t *testing.T, r *repo, path string) {
			t.Helper()
			r.git("worktree", "lock", path)
		}, workspace.BlockLocked},
		"operation in progress": {func(t *testing.T, _ *repo, path string) {
			t.Helper()
			writeFile(t, filepath.Join(runGit(t, path, "rev-parse", "--absolute-git-dir"), "MERGE_HEAD"), runGit(t, path, "rev-parse", "HEAD")+"\n")
		}, workspace.BlockOperation},
		"replaced directory": {func(t *testing.T, _ *repo, path string) {
			t.Helper()
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, workspace.BlockIdentity},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			path := linkedBranch(t, r, "feature")
			commitIn(t, path, "feature.txt", "feature\n")
			r.git("merge", "-q", "--no-ff", "-m", "merge", "feature")
			tc.change(t, r, path)
			got := checkoutAt(t, inspectCleanup(t, r, nil), path)
			if len(got.Blockers) != 1 || got.Blockers[0].Code != tc.want || got.Blockers[0].Detail == "" {
				t.Errorf("blockers = %+v, want only %s", got.Blockers, tc.want)
			}
		})
	}
}

func TestInspectCleanupWithoutAnIntegrationBranchProvesNothing(t *testing.T) {
	r := newRepo(t)
	path := linkedBranch(t, r, "feature")
	commitIn(t, path, "feature.txt", "feature\n")
	r.git("merge", "-q", "--ff-only", "feature")
	r.git("branch", "-m", "main", "trunk")
	report := inspectCleanup(t, r, nil)
	if got := checkoutAt(t, report, path); report.Target.Branch != "" || got.Merge.State != workspace.MergeUnknown || !hasBlocker(got, workspace.BlockTargetUnknown) {
		t.Errorf("target = %+v, checkout = %+v", report.Target, got)
	}
}

type squashFixture struct {
	*repo
	path, tip, squash string
}

func newSquash(t *testing.T) squashFixture {
	t.Helper()
	r := newRepo(t)
	r.git("remote", "add", "origin", "git@github.com:Example/Project.git")
	path := linkedBranch(t, r, "feature")
	tip := commitIn(t, path, "feature.txt", "feature\n")
	r.git("merge", "-q", "--squash", "feature")
	r.git("commit", "-q", "-m", "feature (#1)")
	return squashFixture{repo: r, path: path, tip: tip, squash: r.git("rev-parse", "HEAD")}
}

func (f squashFixture) proof() workspace.SquashProof {
	return workspace.SquashProof{Squashed: true, Head: f.tip, BaseRepository: fixtureRepository, BaseBranch: "main", MergeCommit: f.squash}
}

func answerWith(proofs ...workspace.SquashProof) workspace.SquashLookup {
	return func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) { return proofs, nil }
}

func TestInspectCleanupAcceptsAnExactSquashProof(t *testing.T) {
	f := newSquash(t)
	var asked []workspace.SquashQuery
	report := inspectCleanup(t, f.repo, func(_ context.Context, q workspace.SquashQuery) ([]workspace.SquashProof, error) {
		asked = append(asked, q)
		return []workspace.SquashProof{f.proof()}, nil
	})
	want := workspace.SquashQuery{Repository: fixtureRepository, Branch: "main", Head: f.tip}
	if len(asked) != 1 || asked[0] != want {
		t.Errorf("queries = %+v, want %+v", asked, want)
	}
	got := checkoutAt(t, report, f.path)
	if got.Merge.State != workspace.MergeProven || got.Merge.Evidence != workspace.EvidenceSquash || got.Merge.Commit != f.squash || len(got.Blockers) != 0 {
		t.Errorf("checkout = %+v", got)
	}
}

func TestInspectCleanupRefusesInexactSquashProof(t *testing.T) {
	f := newSquash(t)
	unreachable := f.git("commit-tree", "-p", "main", "-m", "elsewhere", "main^{tree}")
	with := func(change func(*workspace.SquashProof)) workspace.SquashLookup {
		p := f.proof()
		change(&p)
		return answerWith(p)
	}
	for name, lookup := range map[string]workspace.SquashLookup{
		"no provider":         nil,
		"no proof":            answerWith(),
		"two proofs":          answerWith(f.proof(), f.proof()),
		"not a squash":        with(func(p *workspace.SquashProof) { p.Squashed = false }),
		"another head":        with(func(p *workspace.SquashProof) { p.Head = f.squash }),
		"abbreviated head":    with(func(p *workspace.SquashProof) { p.Head = f.tip[:12] }),
		"another repository":  with(func(p *workspace.SquashProof) { p.BaseRepository = "github.com/fork/project" }),
		"another host":        with(func(p *workspace.SquashProof) { p.BaseRepository = "example.com/example/project" }),
		"another base branch": with(func(p *workspace.SquashProof) { p.BaseBranch = "release" }),
		"unreachable result":  with(func(p *workspace.SquashProof) { p.MergeCommit = unreachable }),
		"unknown result":      with(func(p *workspace.SquashProof) { p.MergeCommit = strings.Repeat("a", 40) }),
		"symbolic result":     with(func(p *workspace.SquashProof) { p.MergeCommit = "main" }),
		"unavailable provider": func(context.Context, workspace.SquashQuery) ([]workspace.SquashProof, error) {
			return []workspace.SquashProof{f.proof()}, errors.New("PRIVATE_PROVIDER_DETAIL")
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := checkoutAt(t, inspectCleanup(t, f.repo, lookup), f.path)
			if got.Merge.State == workspace.MergeProven || !hasBlocker(got, workspace.BlockNotMerged) || !hasBlocker(got, workspace.BlockSquashUnproven) {
				t.Errorf("checkout = %+v", got)
			}
			for _, b := range got.Blockers {
				if b.Detail == "" || strings.Contains(b.Detail, "PRIVATE_PROVIDER_DETAIL") {
					t.Errorf("blocker = %+v", b)
				}
			}
		})
	}
	t.Run("tip advanced by an empty commit", func(t *testing.T) {
		runGit(t, f.path, "commit", "-q", "--allow-empty", "-m", "later")
		if got := checkoutAt(t, inspectCleanup(t, f.repo, answerWith(f.proof())), f.path); got.Merge.State == workspace.MergeProven || !hasBlocker(got, workspace.BlockSquashUnproven) {
			t.Errorf("checkout = %+v", got)
		}
	})
}

func TestInspectCleanupStopsWhenCancelled(t *testing.T) {
	r := newRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := workspace.InspectCleanup(ctx, r.dir, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

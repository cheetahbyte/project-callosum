package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Merge states and evidence of a CleanupCheckout.
const (
	MergeProven   = "merged"
	MergeUnproven = "unmerged"
	MergeUnknown  = "unknown"

	EvidenceAncestry = "ancestry"
	EvidenceSquash   = "squash"
)

// Codes of a CleanupBlocker.
const (
	BlockPrimary        = "primary_checkout"
	BlockDetached       = "detached"
	BlockLocked         = "locked"
	BlockIdentity       = "identity_unknown"
	BlockInspection     = "inspection_failed"
	BlockOperation      = "git_operation"
	BlockStaged         = "staged_files"
	BlockUnstaged       = "unstaged_files"
	BlockConflicts      = "conflicts"
	BlockUntracked      = "untracked_files"
	BlockIgnored        = "ignored_files"
	BlockHidden         = "hidden_index_entries"
	BlockSubmodules     = "submodules"
	BlockTargetUnknown  = "target_unknown"
	BlockTargetBranch   = "target_branch"
	BlockDefaultBranch  = "default_branch"
	BlockUnusedBranch   = "unused_branch"
	BlockStartUnknown   = "branch_start_unknown"
	BlockNotMerged      = "not_merged"
	BlockSquashUnproven = "squash_unproven"
)

// RetiredLockReason starts the Git lock reason of every retired checkout.
const RetiredLockReason = "callosum retired checkout"

type (
	// CleanupOptions are the choices of an inspection. Target is the local
	// integration branch, detected when empty. Repository pins the
	// "github.com/owner/name" squash merges must come from. A nil Lookup
	// leaves squash merges unproven. Only limits the report to the
	// checkout at that exact path.
	CleanupOptions struct {
		Target, Repository string
		Only               string
		Lookup             SquashLookup
	}
	// CleanupReport is what Git shows about the worktrees of a repository.
	CleanupReport struct {
		Target    CleanupTarget
		Checkouts []CleanupCheckout
	}
	// CleanupTarget is the local integration branch, empty when unknown.
	CleanupTarget struct {
		Branch, Commit string
	}
	// CleanupCheckout is one registered worktree. A checkout without
	// blockers has passed the Git checks only; that does not authorize
	// removing it.
	CleanupCheckout struct {
		Path, Branch, Tip string
		Primary           bool
		Merge             CleanupMerge
		Blockers          []CleanupBlocker
	}
	// CleanupMerge tells whether the exact tip is merged. Commit is the
	// squash commit for squash evidence.
	CleanupMerge struct {
		State, Evidence, Commit string
	}
	// CleanupBlocker is a reason to keep a checkout.
	CleanupBlocker struct {
		Code, Detail string
	}

	// SquashQuery names the exact merge a SquashLookup is asked about.
	SquashQuery struct {
		Repository, Branch, Head string
	}
	// SquashProof is a trusted provider's record of one merged pull
	// request. Head is its head commit at merge time.
	SquashProof struct {
		Squashed                                      bool
		Head, BaseRepository, BaseBranch, MergeCommit string
	}
	// SquashLookup asks an authenticated pull request provider for the
	// merged pull requests of a query. It is called concurrently.
	SquashLookup func(context.Context, SquashQuery) ([]SquashProof, error)
)

func (c *CleanupCheckout) block(code, detail string) {
	c.Blockers = append(c.Blockers, CleanupBlocker{Code: code, Detail: detail})
}

// InspectCleanup is InspectCleanupWith for a detected integration branch.
func InspectCleanup(ctx context.Context, dir string, lookup SquashLookup) (CleanupReport, error) {
	return InspectCleanupWith(ctx, dir, CleanupOptions{Lookup: lookup})
}

// InspectCleanupWith reports the merge evidence and local state of every
// worktree of the repository containing dir, which may be its common Git
// directory. It changes nothing and omits retired checkouts. The result is a
// snapshot: recheck it before acting.
func InspectCleanupWith(ctx context.Context, dir string, o CleanupOptions) (CleanupReport, error) {
	common, err := inspectGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return CleanupReport{}, err
	}
	family, err := os.Stat(common)
	if err != nil {
		return CleanupReport{}, err
	}
	list, err := inspectGit(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return CleanupReport{}, err
	}
	i := cleanupInspection{dir: dir, family: family, target: cleanupTarget(ctx, dir, o.Target), pinned: o.Repository, lookup: o.Lookup}
	if i.standard, err = defaultBranch(ctx, dir); err != nil {
		return CleanupReport{}, err
	}
	report := CleanupReport{Target: i.target, Checkouts: cleanupCheckouts(list)}
	if o.Only != "" {
		report.Checkouts = slices.DeleteFunc(report.Checkouts, func(c CleanupCheckout) bool { return c.Path != o.Only })
	}
	const maxProbes = 8
	var probes sync.WaitGroup
	slots := make(chan struct{}, maxProbes)
	for n := range report.Checkouts {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		probes.Go(func() {
			defer func() { <-slots }()
			i.inspect(ctx, &report.Checkouts[n])
		})
	}
	probes.Wait()
	if err := ctx.Err(); err != nil {
		return CleanupReport{}, err
	}
	return report, nil
}

func cleanupCheckouts(list string) []CleanupCheckout {
	var out []CleanupCheckout
	for n, record := range strings.Split(strings.TrimRight(list, "\x00"), "\x00\x00") {
		c := CleanupCheckout{Primary: n == 0, Merge: CleanupMerge{State: MergeUnknown}}
		skip := false
		for field := range strings.SplitSeq(record, "\x00") {
			key, value, _ := strings.Cut(field, " ")
			switch key {
			case "worktree":
				c.Path = value
			case "HEAD":
				c.Tip = value
			case "branch":
				c.Branch = strings.TrimPrefix(value, "refs/heads/")
			case "bare":
				skip = true
			case "locked":
				skip = skip || strings.HasPrefix(value, RetiredLockReason)
				c.block(BlockLocked, "Git has this worktree locked")
			}
		}
		if c.Path != "" && !skip {
			out = append(out, c)
		}
	}
	return out
}

func cleanupTarget(ctx context.Context, dir, chosen string) CleanupTarget {
	candidates := []string{"main", "master"}
	if chosen != "" {
		candidates = []string{chosen}
	} else if branch, err := defaultBranch(ctx, dir); err == nil && branch != "" {
		candidates = []string{branch}
	}
	var found []CleanupTarget
	for _, branch := range candidates {
		if ref, err := readBranch(ctx, dir, branch); err == nil && ref.commit != "" && !ref.symbolic {
			found = append(found, CleanupTarget{Branch: branch, Commit: ref.commit})
		}
	}
	if len(found) != 1 {
		return CleanupTarget{}
	}
	return found[0]
}

// defaultBranch is the branch origin/HEAD names, empty when it names none.
func defaultBranch(ctx context.Context, dir string) (string, error) {
	ref, err := inspectGit(ctx, dir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	if answeredNo(err) {
		return "", nil
	}
	return strings.TrimPrefix(ref, "refs/remotes/origin/"), err
}

type branchRef struct {
	commit   string // empty when the branch does not exist
	symbolic bool
}

func readBranch(ctx context.Context, dir, branch string) (branchRef, error) {
	name := "refs/heads/" + branch
	out, err := inspectGit(ctx, dir, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(symref)", name)
	if err != nil {
		return branchRef{}, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if fields := strings.Split(line, "\x00"); len(fields) == 3 && fields[0] == name {
			return branchRef{commit: fields[1], symbolic: fields[2] != ""}, nil
		}
	}
	return branchRef{}, nil
}

type cleanupInspection struct {
	dir      string
	family   os.FileInfo
	target   CleanupTarget
	standard string
	pinned   string
	lookup   SquashLookup
}

func (i cleanupInspection) inspect(ctx context.Context, c *CleanupCheckout) {
	if c.Primary {
		c.block(BlockPrimary, "the primary checkout is never retired")
	}
	root, err := filepath.EvalSymlinks(c.Path)
	if err != nil || !checkoutOf(ctx, root, i.family) || !sameHead(ctx, root, *c) {
		c.block(BlockIdentity, "the path does not hold the checkout Git registered there")
		return
	}
	c.Path = root
	inspectState(ctx, c)
	if c.Branch == "" {
		c.block(BlockDetached, "the checkout is on no branch")
		return
	}
	if c.Branch == i.standard && c.Branch != i.target.Branch {
		c.block(BlockDefaultBranch, "this is the default branch of origin")
	}
	i.inspectMerge(ctx, c)
}

func sameHead(ctx context.Context, root string, c CleanupCheckout) bool {
	head, err := inspectGit(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || head != c.Tip {
		return false
	}
	ref, err := inspectGit(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if c.Branch == "" {
		return answeredNo(err)
	}
	return err == nil && ref == "refs/heads/"+c.Branch
}

func inspectState(ctx context.Context, c *CleanupCheckout) {
	gitDir, err := inspectGit(ctx, c.Path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		c.block(BlockInspection, "the Git directory could not be read")
		return
	}
	for _, name := range []string{
		"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "rebase-merge", "rebase-apply", "sequencer", "index.lock", "HEAD.lock",
	} {
		if _, err = os.Lstat(filepath.Join(gitDir, name)); !errors.Is(err, os.ErrNotExist) {
			c.block(BlockOperation, "a Git operation is in progress ("+name+")")
			break
		}
	}
	status, err := inspectGit(ctx, c.Path, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		c.block(BlockInspection, "the working tree status could not be read")
		return
	}
	index, err := inspectGit(ctx, c.Path, "ls-files", "--stage", "-v", "-z")
	if err != nil {
		c.block(BlockInspection, "the index could not be read")
		return
	}
	blockStatus(c, status)
	blockIndex(c, index)
}

func blockStatus(c *CleanupCheckout, status string) {
	counts := map[string]int{}
	for entry := range strings.SplitSeq(status, "\x00") {
		if len(entry) < 4 {
			continue
		}
		x, y := entry[0], entry[1]
		switch code := entry[:2]; {
		case code == "??":
			counts[BlockUntracked]++
		case code == "!!":
			counts[BlockIgnored]++
		case x == 'U' || y == 'U' || code == "AA" || code == "DD":
			counts[BlockConflicts]++
		default:
			if x != ' ' {
				counts[BlockStaged]++
			}
			if y != ' ' {
				counts[BlockUnstaged]++
			}
		}
	}
	for _, kind := range []struct{ code, name string }{
		{BlockConflicts, "conflicted"}, {BlockStaged, "staged"}, {BlockUnstaged, "unstaged"},
		{BlockUntracked, "untracked"}, {BlockIgnored, "ignored"},
	} {
		if n := counts[kind.code]; n > 0 {
			c.block(kind.code, fmt.Sprintf("%d %s paths", n, kind.name))
		}
	}
}

func blockIndex(c *CleanupCheckout, index string) {
	var hidden, submodules int
	for entry := range strings.SplitSeq(index, "\x00") {
		tag, rest, ok := strings.Cut(entry, " ")
		if !ok {
			continue
		}
		if tag == "S" || tag != strings.ToUpper(tag) {
			hidden++
		}
		if strings.HasPrefix(rest, "160000 ") {
			submodules++
		}
	}
	if hidden > 0 {
		c.block(BlockHidden, fmt.Sprintf("%d index entries hide changes from Git status", hidden))
	}
	if submodules > 0 {
		c.block(BlockSubmodules, fmt.Sprintf("%d submodules are not inspected", submodules))
	}
}

func (i cleanupInspection) inspectMerge(ctx context.Context, c *CleanupCheckout) {
	switch i.target.Branch {
	case "":
		c.block(BlockTargetUnknown, "no single local integration branch could be determined")
		return
	case c.Branch:
		c.block(BlockTargetBranch, "this is the integration branch")
		return
	}
	merged, err := ancestor(ctx, i.dir, c.Tip, i.target.Commit)
	if err != nil {
		c.block(BlockInspection, "the ancestry of the tip could not be read")
		return
	}
	merge := CleanupMerge{State: MergeProven, Evidence: EvidenceAncestry}
	if !merged {
		c.Merge.State = MergeUnproven
		commit, refusal := i.squashed(ctx, c.Tip)
		if refusal != "" {
			c.block(BlockNotMerged, "the tip is not contained in "+i.target.Branch)
			c.block(BlockSquashUnproven, refusal)
		}
		merge = CleanupMerge{State: MergeProven, Evidence: EvidenceSquash, Commit: commit}
	}
	if blockUnlessAdvanced(ctx, i.dir, c) && (merged || merge.Commit != "") {
		c.Merge = merge
	}
}

// blockUnlessAdvanced accepts a merge only for a branch whose reflog still
// records its creation at another commit than its tip.
func blockUnlessAdvanced(ctx context.Context, dir string, c *CleanupCheckout) bool {
	log, err := inspectGit(ctx, dir, "log", "--walk-reflogs", "--no-show-signature", "--format=%H %gs", "refs/heads/"+c.Branch, "--")
	lines := strings.Split(log, "\n")
	start, subject, _ := strings.Cut(lines[len(lines)-1], " ")
	switch {
	case err != nil || !strings.HasPrefix(subject, "branch: Created from "):
		c.block(BlockStartUnknown, "the commit the branch started at is not recorded")
	case start == c.Tip:
		c.Merge.State = MergeUnproven
		c.block(BlockUnusedBranch, "the branch is still at its starting commit")
	default:
		return true
	}
	return false
}

// squashed returns the squash commit of tip, or why there is no exact proof.
func (i cleanupInspection) squashed(ctx context.Context, tip string) (commit, refusal string) {
	if i.lookup == nil {
		return "", "no trusted pull request provider is available"
	}
	query := SquashQuery{Repository: GitHubRepository(ctx, i.dir, i.target.Branch), Branch: i.target.Branch, Head: tip}
	if i.pinned != "" && !strings.EqualFold(i.pinned, query.Repository) {
		return "", "the remote of " + i.target.Branch + " is no longer " + i.pinned
	}
	if query.Repository == "" {
		return "", "the integration branch has no GitHub remote"
	}
	proofs, err := i.lookup(ctx, query)
	switch {
	case err != nil:
		return "", "the pull request provider is unavailable"
	case len(proofs) == 0:
		return "", "the provider knows no merged pull request of this tip"
	case len(proofs) > 1:
		return "", "the provider returned more than one pull request"
	}
	p := proofs[0]
	switch {
	case !p.Squashed:
		return "", "the pull request was not squash-merged"
	case p.Head != tip:
		return "", "the pull request was merged at another head"
	case !strings.EqualFold(p.BaseRepository, query.Repository):
		return "", "the pull request belongs to another repository"
	case p.BaseBranch != query.Branch:
		return "", "the pull request was merged into another branch"
	case !commitID(p.MergeCommit):
		return "", "the provider did not name an exact merge commit"
	}
	if reached, err := ancestor(ctx, i.dir, p.MergeCommit, i.target.Commit); err != nil || !reached {
		return "", "the squash commit is not reachable from local " + i.target.Branch
	}
	return p.MergeCommit, ""
}

// GitHubRepository names the "github.com/owner/name" the remote of the local
// branch target resolves to, or "" when it is not on GitHub.
func GitHubRepository(ctx context.Context, dir, target string) string {
	if target == "" {
		return ""
	}
	remote, err := inspectGit(ctx, dir, "config", "--get", "branch."+target+".remote")
	if err != nil {
		if !answeredNo(err) {
			return ""
		}
		remote = "origin"
	}
	address, err := inspectGit(ctx, dir, "remote", "get-url", "--", remote)
	if err != nil {
		return ""
	}
	address = strings.ToLower(address)
	for _, prefix := range []string{"https://github.com/", "ssh://git@github.com/", "git@github.com:"} {
		if name, ok := strings.CutPrefix(address, prefix); ok {
			name = strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")
			if owner, repo, ok := strings.Cut(name, "/"); ok && owner != "" && repo != "" && !strings.Contains(repo, "/") {
				return "github.com/" + name
			}
		}
	}
	return ""
}

func ancestor(ctx context.Context, dir, commit, of string) (bool, error) {
	_, err := inspectGit(ctx, dir, "merge-base", "--is-ancestor", commit, of)
	if answeredNo(err) {
		return false, nil
	}
	return err == nil, err
}

func commitID(id string) bool {
	_, err := hex.DecodeString(id)
	return err == nil && (len(id) == 40 || len(id) == 64) && strings.ToLower(id) == id
}

// answeredNo reports the exit status by which Git answers a query negatively.
func answeredNo(err error) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() == 1
}

// inspectGit runs a reading git command that ignores replacement objects and
// grafts, starts no file system monitor and fetches nothing.
func inspectGit(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{
		"--no-pager", "--no-replace-objects", "--no-optional-locks", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-C", dir,
	}, args...)
	cmd := exec.CommandContext(ctx, "git", full...) //nolint:gosec // G204: fixed git executable; callers pass fixed commands and full ref names or commit IDs.
	cmd.Env = append(gitEnvironment(), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_GRAFT_FILE="+os.DevNull)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

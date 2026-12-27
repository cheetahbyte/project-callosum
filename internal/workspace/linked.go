package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Linked is a writable workspace provisioned for parallel work: a linked Git
// worktree, detached at an exact commit, that the source repository lists
// among its worktrees.
type Linked struct {
	ID         string // random identifier, also the directory name
	Path       string // absolute, symlink-free root of the checkout
	Repository string // absolute common Git directory shared with the source
	Base       string // full ID of the commit checked out at provisioning
	Created    Creation
}

// Provision adds a detached linked worktree of the repository containing
// source at revision (default HEAD) under root, which is created if needed
// and must lie outside the repository and all of its checkouts. Both paths
// must be absolute. It creates no branch or commit and does not change the
// source checkout: its files, index, HEAD and branches. Repository hooks do
// not run and ambient GIT_* variables are ignored.
//
// Provision deletes nothing it did not just create empty.
func Provision(ctx context.Context, source, revision, root string) (Linked, error) {
	return ProvisionBranch(ctx, source, revision, root, "")
}

// ProvisionBranch provisions a worktree and optionally creates a new branch.
// Created is zero without a branch, or when proof of the creation could not be
// recorded; the workspace is usable either way.
func ProvisionBranch(ctx context.Context, source, revision, root, branch string) (Linked, error) {
	if revision == "" {
		revision = "HEAD"
	}
	switch {
	case strings.HasPrefix(revision, "-") || strings.ContainsRune(revision, 0):
		return Linked{}, fmt.Errorf("invalid revision %q", revision)
	case !filepath.IsAbs(source) || !filepath.IsAbs(root):
		return Linked{}, fmt.Errorf("the source %q and the root %q must be absolute: %w", source, root, ErrInvalid)
	}
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return Linked{}, fmt.Errorf("%s: %s: %w", source, reason(err), ErrInvalid)
	}
	if branch != "" {
		if strings.HasPrefix(branch, "-") || branch == "HEAD" {
			return Linked{}, fmt.Errorf("invalid branch %q: %w", branch, ErrInvalid)
		}
		if _, refErr := git(ctx, source, "check-ref-format", "refs/heads/"+branch); refErr != nil {
			return Linked{}, fmt.Errorf("invalid branch %q: %w", branch, refErr)
		}
	}
	repository, err := git(ctx, source, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Linked{}, fmt.Errorf("%s is not in a Git repository: %w", source, err)
	}
	base, err := git(ctx, source, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return Linked{}, fmt.Errorf("unknown revision %q: %w", revision, err)
	}
	// A root inside a checkout of this repository would appear there as
	// untracked; one inside the Git directory would mix with Git's data.
	if err = outsideRepository(ctx, source, repository, root); err != nil {
		return Linked{}, err
	}
	if err = os.MkdirAll(root, 0o700); err != nil {
		return Linked{}, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return Linked{}, err
	}
	// Check again now that the root exists, in case a link moved it.
	if err = outsideRepository(ctx, source, repository, root); err != nil {
		return Linked{}, err
	}
	id := strings.ToLower(rand.Text())
	path := filepath.Join(root, id)
	// Reserve the path exclusively; git accepts an existing empty directory.
	if err = os.Mkdir(path, 0o700); err != nil {
		return Linked{}, err
	}
	args := []string{"worktree", "add", "--quiet"}
	if branch == "" {
		args = append(args, "--detach")
	} else {
		args = append(args, "-b", branch)
	}
	quiet, err := withoutHooks(ctx, source)
	if err == nil {
		_, err = gitWith(ctx, source, quiet, append(args, "--", path, base)...)
	}
	if err != nil {
		_ = os.Remove(path) // Succeeds only while the directory is still empty.
		return Linked{}, err
	}
	linked := Linked{ID: id, Path: path, Repository: filepath.Clean(repository), Base: base}
	if branch != "" {
		if created, captureErr := captureCreation(ctx, linked, branch); captureErr == nil {
			linked.Created = created
		}
	}
	return linked, nil
}

// worktrees lists the paths of the repository's worktrees, the main one (or
// the bare repository) first.
func worktrees(ctx context.Context, dir string) ([]string, error) {
	out, err := git(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var list []string
	for field := range strings.SplitSeq(out, "\x00") {
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			list = append(list, path)
		}
	}
	if len(list) == 0 {
		return nil, errors.New("git worktree list returned no worktrees")
	}
	return list, nil
}

// outsideRepository refuses a root inside the Git directory or any checkout
// of the repository.
func outsideRepository(ctx context.Context, source, repository, root string) error {
	list, err := worktrees(ctx, source)
	if err != nil {
		return err
	}
	for _, dir := range append([]string{repository}, list...) {
		if within(dir, root) {
			return fmt.Errorf("workspace root %s is inside the repository at %s: %w", root, dir, ErrInvalid)
		}
	}
	return nil
}

// git runs the installed git in dir with repository hooks disabled and
// without ambient GIT_* variables, which could redirect it elsewhere.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	return gitWith(ctx, dir, nil, args...)
}

func gitWith(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "--no-optional-locks", "-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", full...) //nolint:gosec // G204: fixed git executable; arguments are option-terminated or validated above.
	cmd.Env = append(gitEnvironment(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

func gitEnvironment() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0")
}

// within reports whether path is dir or inside it. It compares file
// identity, so symbolic links and case-insensitive names cannot hide the
// relation. A dir that does not exist contains nothing.
func within(dir, path string) bool {
	target, err := os.Stat(dir)
	if err != nil {
		return false
	}
	path = filepath.Clean(path)
	// Resolve the longest existing prefix; what lies below does not exist
	// yet and is created inside it.
	for {
		if _, statErr := os.Lstat(path); statErr == nil {
			break
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return true // Unresolvable: assume the worst.
	}
	for p := resolved; ; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil && os.SameFile(info, target) {
			return true
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}

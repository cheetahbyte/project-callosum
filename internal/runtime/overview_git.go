package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// checkoutProbe is what a path holds now, whatever Git has registered there.
type checkoutProbe struct {
	ProjectCheckout
	top, family string // empty outside Git
}

// inspectCheckouts lists seeds and every worktree registered in their
// repositories, in that order. A path that no longer holds what a repository
// registered there is listed as unavailable, and the repository now found
// there adds nothing.
func inspectCheckouts(ctx context.Context, seeds []string) ([]ProjectCheckout, error) {
	probes := probeCheckouts(ctx, seeds)
	registered := map[string][]string{}
	for _, p := range probes {
		if p.family == "" || registered[p.family] != nil {
			continue
		}
		paths, err := registeredCheckouts(ctx, p.Path, p.family)
		if err != nil {
			return nil, err
		}
		registered[p.family] = paths
	}
	claims := func(path string) (families []string) {
		for family, paths := range registered {
			for _, registeredPath := range paths {
				if registeredPath == path {
					families = append(families, family)
				}
			}
		}
		return families
	}
	contradicted := func(p checkoutProbe) bool {
		return slices.ContainsFunc(append(claims(p.Path), claims(p.top)...), func(family string) bool { return family != p.family })
	}
	paths := slices.Clone(seeds)
	for _, p := range probes {
		if p.family != "" && !contradicted(p) {
			paths = append(paths, registered[p.family]...)
		}
	}
	var unique []string
	for _, path := range paths {
		if !slices.Contains(unique, path) {
			unique = append(unique, path)
		}
	}
	probes = append(probes, probeCheckouts(ctx, unique[len(seeds):])...)
	out := make([]ProjectCheckout, len(probes))
	for i, p := range probes {
		out[i] = p.ProjectCheckout
		switch {
		case p.Unavailable != "":
		case contradicted(p):
			out[i] = ProjectCheckout{Path: p.Path, Unavailable: "the folder was replaced: it is not the worktree registered there"}
		case len(claims(p.Path)) > 1:
			out[i] = ProjectCheckout{Path: p.Path, Unavailable: "git has more than one worktree registered there"}
		}
	}
	return out, ctx.Err()
}

func probeCheckouts(ctx context.Context, paths []string) []checkoutProbe {
	const maxProbes = 8
	probes := make([]checkoutProbe, len(paths))
	slots := make(chan struct{}, maxProbes)
	var wait sync.WaitGroup
	for i, path := range paths {
		slots <- struct{}{}
		wait.Go(func() {
			defer func() { <-slots }()
			probe, err := probeCheckout(ctx, path)
			if err != nil {
				probe = checkoutProbe{ProjectCheckout: ProjectCheckout{Unavailable: err.Error()}}
			}
			probe.Path = path
			probes[i] = probe
		})
	}
	wait.Wait()
	return probes
}

func probeCheckout(ctx context.Context, path string) (checkoutProbe, error) {
	var p checkoutProbe
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, errors.New("the folder is missing")
	}
	if err != nil {
		return p, fmt.Errorf("the folder cannot be read: %w", err)
	}
	if resolved != path {
		return p, errors.New("the folder was replaced by a link to " + resolved)
	}
	info, err := os.Stat(path)
	if err != nil {
		return p, fmt.Errorf("the folder cannot be read: %w", err)
	}
	if !info.IsDir() {
		return p, errors.New("the path is no longer a folder")
	}
	p.Identity = directoryIdentity(info)
	out, err := overviewGit(ctx, path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--git-dir")
	if err != nil {
		_, entryErr := os.Lstat(filepath.Join(path, ".git"))
		if errors.Is(entryErr, os.ErrNotExist) && strings.Contains(err.Error(), "not a git repository (or any") {
			return p, nil
		}
		return p, fmt.Errorf("git cannot read the checkout: %w", err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 3 {
		return p, errors.New("git cannot name the checkout")
	}
	var gitDir string
	p.top, p.family, gitDir = lines[0], filepath.Clean(lines[1]), filepath.Clean(lines[2])
	if gitDir != p.family {
		if err = registeredHere(gitDir, p.top); err != nil {
			return p, err
		}
	}
	gitInfo, err := os.Stat(gitDir)
	if err != nil {
		return p, fmt.Errorf("git cannot read the checkout: %w", err)
	}
	if p.Identity != "" {
		p.Identity += "-" + directoryIdentity(gitInfo)
	}
	p.Branch, _ = overviewGit(ctx, path, "symbolic-ref", "--quiet", "--short", "HEAD")
	p.Commit, _ = overviewGit(ctx, path, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if p.Branch == "" && p.Commit == "" {
		return p, errors.New("git cannot read the current commit")
	}
	return p, nil
}

// registeredHere refuses a worktree that was moved over another one: its Git
// directory still names the place it was registered at.
func registeredHere(gitDir, top string) error {
	data, err := os.ReadFile(filepath.Join(gitDir, "gitdir")) //nolint:gosec // The worktree registration that Git itself named.
	if err != nil {
		return fmt.Errorf("git cannot read the checkout: %w", err)
	}
	at := strings.TrimSpace(string(data))
	if !filepath.IsAbs(at) {
		at = filepath.Join(gitDir, at)
	}
	if filepath.Dir(filepath.Clean(at)) != top {
		return errors.New("the folder holds a worktree that is registered at another path")
	}
	return nil
}

// registeredCheckouts lists the worktree paths of the repository at dir. One
// registered twice is listed twice.
func registeredCheckouts(ctx context.Context, dir, family string) ([]string, error) {
	out, err := overviewGit(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for record := range strings.SplitSeq(out, "\x00\x00") {
		fields := strings.Split(record, "\x00")
		path, ok := strings.CutPrefix(fields[0], "worktree ")
		preserved := slices.ContainsFunc(fields, func(field string) bool {
			return strings.HasPrefix(field, "locked "+workspace.RetiredLockReason)
		})
		if ok && path != family && !preserved && !slices.Contains(fields, "bare") {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// overviewGit only reads: hooks, optional locks and ambient GIT_* variables
// are off.
func overviewGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "--no-optional-locks", "-C", dir}, args...)...) //nolint:gosec // Fixed read-only Git commands.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") }), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

var (
	// ErrWorkspaceRetired refuses work in a checkout that cleanup moved away
	// or is moving now. Its saved conversations stay readable.
	ErrWorkspaceRetired = history.ErrWorkspaceRetired
	// ErrWorkspaceNotManaged refuses Keep and Release for a checkout that has
	// no creation record.
	ErrWorkspaceNotManaged = history.ErrCheckoutNotManaged
	// ErrRetirementNotFound refuses restoring an unknown retirement.
	ErrRetirementNotFound = history.ErrRetirementNotFound
	// ErrCleanupBusy means another process is sweeping this data directory.
	ErrCleanupBusy = errors.New("another workspace cleanup is running")
)

// DefaultCleanupGrace is the grace period of a policy that names none.
const DefaultCleanupGrace = 24 * time.Hour

type (
	// WorkspaceCleanupPolicy is the opt-in cleanup choice of one repository
	// (spec 0091). Repository is the GitHub repository pinned when GitHub was
	// enabled and is ignored as input.
	WorkspaceCleanupPolicy struct {
		Enabled      bool          `json:"enabled"`
		Target       string        `json:"target"`
		Grace        time.Duration `json:"grace_ns"`
		DeleteBranch bool          `json:"delete_branch"`
		GitHub       bool          `json:"github"`
		Repository   string        `json:"repository"`
	}
	// WorkspaceRetirement records one retirement and what it completed. State
	// is "retiring", "retired", "partial", "abandoned" or "restored".
	WorkspaceRetirement struct {
		ID           string                    `json:"id"`
		Path         string                    `json:"path"`
		Branch       string                    `json:"branch"`
		Tip          string                    `json:"tip"`
		Target       string                    `json:"target"`
		TargetCommit string                    `json:"target_commit"`
		Evidence     string                    `json:"evidence"`
		RecoveryPath string                    `json:"recovery_path"`
		State        string                    `json:"state"`
		StartedAt    time.Time                 `json:"started_at"`
		UpdatedAt    time.Time                 `json:"updated_at"`
		Steps        []WorkspaceRetirementStep `json:"steps"`
	}
	// WorkspaceRetirementStep is one observed step. Name is "checkout",
	// "branch" or "restore"; Outcome is "done", "kept", "failed" or "unknown".
	WorkspaceRetirementStep struct {
		Name    string    `json:"name"`
		Outcome string    `json:"outcome"`
		Detail  string    `json:"detail"`
		At      time.Time `json:"at"`
	}
	// WorkspaceSweepView is what one automatic pass did.
	WorkspaceSweepView struct {
		Version     int                     `json:"version"`
		CheckedAt   time.Time               `json:"checked_at"`
		Retirements []WorkspaceRetirement   `json:"retirements"`
		Failures    []WorkspaceSweepFailure `json:"failures"`
	}
	// WorkspaceSweepFailure names a repository or checkout a pass skipped.
	WorkspaceSweepFailure struct {
		Path   string `json:"path"`
		Detail string `json:"detail"`
	}
)

// SetWorkspaceCleanup saves the cleanup choice for the repository of the
// workspace. Any change, including disabling, cancels pending countdowns.
// Enabling GitHub pins the repository the target's remote names now.
func (rt *Runtime) SetWorkspaceCleanup(ctx context.Context, p WorkspaceCleanupPolicy) (WorkspaceCleanupPolicy, error) {
	store, repository, err := rt.openRepository(ctx)
	if err != nil {
		return WorkspaceCleanupPolicy{}, err
	}
	defer func() { _ = store.Close() }()
	next := history.CleanupPolicy{Repository: repository}
	if p.Enabled {
		if next, err = enabledPolicy(ctx, repository, p); err != nil {
			return WorkspaceCleanupPolicy{}, err
		}
	}
	saved, err := store.SaveCleanupPolicy(ctx, next)
	return policyView(saved), err
}

func enabledPolicy(ctx context.Context, repository string, p WorkspaceCleanupPolicy) (history.CleanupPolicy, error) {
	next := history.CleanupPolicy{
		Repository: repository, Enabled: true, Target: p.Target, Grace: p.Grace, DeleteBranch: p.DeleteBranch, GitHub: p.GitHub,
	}
	if p.Grace < 0 {
		return next, &inference.InputError{Field: "grace", Message: "the grace period must not be negative"}
	}
	if p.Grace == 0 {
		next.Grace = DefaultCleanupGrace
	}
	if p.Target == "" {
		return next, &inference.InputError{Field: "target", Message: "choose the local integration branch"}
	}
	commit, err := workspace.LocalBranch(ctx, repository, p.Target)
	if err != nil {
		return next, err
	}
	if commit == "" {
		return next, &inference.InputError{Field: "target", Message: fmt.Sprintf("there is no local branch %q", p.Target)}
	}
	if p.GitHub {
		if next.GitHubRepository = workspace.GitHubRepository(ctx, repository, p.Target); next.GitHubRepository == "" {
			return next, &inference.InputError{Field: "github", Message: fmt.Sprintf("the remote of %q is not a github.com repository", p.Target)}
		}
	}
	return next, nil
}

// KeepWorkspace excludes the created checkout at path from cleanup until
// ReleaseWorkspace. A retirement already under way finishes first, and Keep
// then fails with ErrWorkspaceRetired.
func (rt *Runtime) KeepWorkspace(ctx context.Context, path string) error {
	return rt.setKept(ctx, path, true)
}

// ReleaseWorkspace makes a kept checkout subject to cleanup again, with a
// fresh grace period.
func (rt *Runtime) ReleaseWorkspace(ctx context.Context, path string) error {
	return rt.setKept(ctx, path, false)
}

func (rt *Runtime) setKept(ctx context.Context, path string, kept bool) error {
	if !filepath.IsAbs(path) {
		return &inference.InputError{Field: "path", Message: "the workspace path must be absolute"}
	}
	path = resolveExisting(filepath.Clean(path))
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	store, repository, err := rt.openRepository(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	release, err := holdCheckout(ctx, store, path)
	if err != nil {
		return err
	}
	defer release()
	return store.SetCheckoutKept(ctx, repository, path, kept)
}

// HoldWorkspace keeps cleanup away from the workspace until release, which
// may be called more than once. Take it before starting a terminal there and
// release it after the terminal's process ended. The hold ends with the
// process. It fails with ErrWorkspaceRetired once the workspace is retired.
func (rt *Runtime) HoldWorkspace(ctx context.Context) (release func(), err error) {
	store, dir, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	records, err := store.ManagedCheckouts(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, c := range records {
		if strings.HasPrefix(dir, c.Path+string(filepath.Separator)) {
			dir = c.Path
			break
		}
	}
	release, err = holdCheckout(ctx, store, dir)
	if err != nil {
		return nil, err
	}
	if c := recordOf(records, dir); c != nil {
		if _, err = store.MarkCheckout(ctx, c.ID, "", "terminal opened", rt.clock()()); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func holdCheckout(ctx context.Context, store *history.Store, path string) (func(), error) {
	release, err := store.HoldCheckout(ctx, path)
	if errors.Is(err, history.ErrConflict) {
		return nil, fmt.Errorf("cleanup is checking this workspace; try again: %w", ErrWorkspaceBusy)
	}
	if err != nil {
		return nil, err
	}
	_, retired, err := store.RetiredWorkspace(ctx, path)
	if err == nil && retired {
		err = ErrWorkspaceRetired
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (rt *Runtime) openRepository(ctx context.Context) (*history.Store, string, error) {
	store, dir, err := rt.openHistory(ctx)
	if err != nil {
		return nil, "", err
	}
	repository, err := cleanupRepository(ctx, store, dir)
	if err != nil {
		_ = store.Close() // the unknown repository is the error to report
		return nil, "", err
	}
	return store, repository, nil
}

// cleanupRepository is the common Git directory of dir, also when dir is the
// path of a retired checkout.
func cleanupRepository(ctx context.Context, store *history.Store, dir string) (string, error) {
	r, retired, err := store.RetiredWorkspace(ctx, dir)
	if err != nil {
		return "", err
	}
	if retired {
		return r.Repository, nil
	}
	return workspace.Repository(ctx, dir)
}

// retiredPaths lists the former paths of the retired checkouts of dir's
// repository, whose conversations stay readable.
func retiredPaths(ctx context.Context, store *history.Store, dir string) ([]string, error) {
	all, err := store.Retirements(ctx, "")
	if err != nil || len(all) == 0 {
		return nil, err
	}
	repository, err := cleanupRepository(ctx, store, dir)
	if err != nil {
		return nil, ctx.Err()
	}
	var paths []string
	for _, r := range all {
		switch r.State {
		case history.RetirementRetiring, history.RetirementRetired, history.RetirementPartial:
			if r.Repository == repository && r.Path != dir {
				paths = append(paths, r.Path)
			}
		}
	}
	return paths, nil
}

func policyView(p history.CleanupPolicy) WorkspaceCleanupPolicy {
	return WorkspaceCleanupPolicy{
		Enabled: p.Enabled, Target: p.Target, Grace: p.Grace, DeleteBranch: p.DeleteBranch, GitHub: p.GitHub, Repository: p.GitHubRepository,
	}
}

func retirementView(r history.CheckoutRetirement) WorkspaceRetirement {
	view := WorkspaceRetirement{
		ID: r.ID, Path: r.Path, Branch: r.Branch, Tip: r.Tip, Target: r.Target, TargetCommit: r.TargetCommit, Evidence: r.Evidence,
		RecoveryPath: r.Recovery, State: r.State, StartedAt: r.StartedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
		Steps: make([]WorkspaceRetirementStep, len(r.Steps)),
	}
	for i, step := range r.Steps {
		view.Steps[i] = WorkspaceRetirementStep{Name: step.Name, Outcome: step.Outcome, Detail: step.Detail, At: step.At.UTC()}
	}
	return view
}

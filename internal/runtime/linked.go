package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// CreatedWorkspaceView is a workspace that CreateWorkspace provisioned, as a
// JSON-encodable value like the client read views, with their version.
type CreatedWorkspaceView struct {
	Version int    `json:"version"`
	Path    string `json:"path"`    // absolute, symlink-free root of the new checkout
	Base    string `json:"base"`    // full ID of the commit it checked out
	Source  string `json:"source"`  // the workspace it was created from
	Managed bool   `json:"managed"` // its creation is on record, so cleanup may retire it once enabled
}

// workspacesDir is where CreateWorkspace provisions, below the data
// directory and so outside every repository a user works in.
const workspacesDir = "workspaces"

// CreateWorkspace provisions a second, clean writable checkout of the
// workspace's Git repository for parallel work: a detached linked worktree
// at revision (default HEAD) under the data directory. Agent runs there have
// their own writer slot, conversations and work history. The workspace's
// own checkout, index, HEAD and branches do not change, so it works while an
// agent run holds the workspace. It runs no agent and contacts no model.
// Cleanup never retires a detached workspace (spec 0091).
func (rt *Runtime) CreateWorkspace(ctx context.Context, revision string) (CreatedWorkspaceView, error) {
	return rt.createWorkspace(ctx, revision, "")
}

// CreateNamedWorkspace is CreateWorkspace on a new local branch. The creation
// of both together is recorded, so that an enabled cleanup policy may retire
// them (spec 0091).
func (rt *Runtime) CreateNamedWorkspace(ctx context.Context, revision, branch string) (CreatedWorkspaceView, error) {
	if branch == "" {
		return CreatedWorkspaceView{}, &inference.InputError{Field: "branch", Message: "name the new branch"}
	}
	return rt.createWorkspace(ctx, revision, branch)
}

func (rt *Runtime) createWorkspace(ctx context.Context, revision, branch string) (CreatedWorkspaceView, error) {
	switch {
	case rt.opt.DataDir == "":
		return CreatedWorkspaceView{}, ErrNoDataDir
	case !filepath.IsAbs(rt.opt.DataDir):
		return CreatedWorkspaceView{}, ErrDataDirRelative
	}
	source, err := rt.canonicalWorkspace()
	if err != nil {
		return CreatedWorkspaceView{}, err
	}
	linked, err := workspace.ProvisionBranch(ctx, source, revision, filepath.Join(rt.opt.DataDir, workspacesDir), branch)
	if err != nil {
		return CreatedWorkspaceView{}, err
	}
	return CreatedWorkspaceView{Version: ReadVersion, Path: linked.Path, Base: linked.Base, Source: source, Managed: rt.recordCreation(ctx, linked)}, nil
}

// recordCreation reports whether the creation is on record. The checkout is
// usable without one but is then never cleaned up.
func (rt *Runtime) recordCreation(ctx context.Context, linked workspace.Linked) bool {
	if linked.Created == (workspace.Creation{}) {
		return false
	}
	ctx, cancel := rt.bounded(ctx)
	defer cancel()
	repository, err := workspace.Repository(ctx, linked.Path)
	if err != nil {
		return false
	}
	creation, err := json.Marshal(linked.Created)
	if err != nil {
		return false
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return false
	}
	defer func() { _ = store.Close() }()
	_, err = store.RecordManagedCheckout(ctx, history.ManagedCheckout{
		Path: linked.Path, Repository: repository, Branch: linked.Created.Branch, Base: linked.Base, Creation: string(creation),
	})
	return err == nil
}

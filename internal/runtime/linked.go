package runtime

import (
	"context"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// CreatedWorkspaceView is a workspace that CreateWorkspace provisioned, as a
// JSON-encodable value like the client read views, with their version.
type CreatedWorkspaceView struct {
	Version int    `json:"version"`
	Path    string `json:"path"`   // absolute, symlink-free root of the new checkout
	Base    string `json:"base"`   // full ID of the commit it checked out
	Source  string `json:"source"` // the workspace it was created from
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
// Nothing removes a created workspace yet (spec 0035).
func (rt *Runtime) CreateWorkspace(ctx context.Context, revision string) (CreatedWorkspaceView, error) {
	return rt.createWorkspace(ctx, revision, "")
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
	return CreatedWorkspaceView{Version: ReadVersion, Path: linked.Path, Base: linked.Base, Source: source}, nil
}

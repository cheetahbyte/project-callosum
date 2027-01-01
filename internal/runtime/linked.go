package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

type CreatedWorkspaceView struct {
	Version int    `json:"version"`
	Path    string `json:"path"`
	Base    string `json:"base"`
	Source  string `json:"source"`
	Managed bool   `json:"managed"`
}

const workspacesDir = "workspaces"

func (rt *Runtime) CreateWorkspace(ctx context.Context, revision string) (CreatedWorkspaceView, error) {
	return rt.createWorkspace(ctx, revision, "")
}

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

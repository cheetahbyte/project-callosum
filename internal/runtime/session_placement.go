package runtime

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// SessionPlacement selects a new local checkout for an assignment.
type SessionPlacement struct {
	Worktree bool
	Revision string
	Branch   string
}

func (rt *Runtime) assignPlaced(ctx context.Context, project, assistant, instruction, id string, opt AgentRunOptions) (AgentRun, inference.Result, error) {
	placement := opt.Placement
	if !placement.Worktree {
		return AgentRun{}, inference.Result{}, &inference.InputError{Field: "placement", Message: "branch and revision require a new worktree"}
	}
	here, err := rt.ProjectHere(ctx)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	if here.ID != project {
		return AgentRun{}, inference.Result{}, ErrNoProject
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	defer func() { _ = store.Close() }()
	release, err := store.LockAssignmentPlacement(ctx, fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	defer func() { release() }()
	view, err := store.ViewProject(ctx, project)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	target, err := assignmentCheckout(view, assistant, id)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	options := rt.opt
	if target == "" {
		created, createErr := rt.createWorkspace(ctx, placement.Revision, placement.Branch)
		if createErr != nil {
			return AgentRun{}, inference.Result{}, createErr
		}
		options.Workspace = created.Path
		if _, err := New(options).AttachToProject(ctx, project); err != nil {
			return AgentRun{}, inference.Result{}, fmt.Errorf("attach created checkout %s: %w", created.Path, err)
		}
	} else {
		options.Workspace = target
	}
	observe := opt.Observe
	opt.Observe = func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" {
			release()
			release = func() {}
		}
		if observe != nil {
			observe(e)
		}
	}
	opt.Placement, opt.ID = SessionPlacement{}, id
	return New(options).AssignWork(ctx, project, assistant, instruction, opt)
}

func assignmentCheckout(view ProjectView, assistant, id string) (string, error) {
	var target string
	var member bool
	for _, a := range view.Agents {
		if a.Assistant.ID == assistant && !a.Removed() {
			member = true
		}
		for _, w := range a.Work {
			if w.ID != id {
				continue
			}
			if a.Assistant.ID != assistant || w.Kind != history.WorkAssignment {
				return "", ErrWorkReused
			}
			target = w.Workspace
		}
	}
	if !member {
		return "", ErrNotProjectAgent
	}
	return target, nil
}

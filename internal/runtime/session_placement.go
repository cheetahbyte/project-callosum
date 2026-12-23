package runtime

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

// SessionPlacement selects a new local checkout for a new conversation.
type SessionPlacement struct {
	Worktree bool
	Revision string
	Branch   string
}

func (rt *Runtime) assignPlaced(ctx context.Context, project, assistant, instruction, id string, opt AgentRunOptions) (AgentRun, inference.Result, error) {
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
		created, createErr := rt.provisionSessionCheckout(ctx, project, opt.Machine, opt.Placement)
		if createErr != nil {
			return AgentRun{}, inference.Result{}, createErr
		}
		options.Workspace = created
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
	opt.Placement, opt.ID, opt.placedSession = SessionPlacement{}, id, true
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

func validatePlacement(p SessionPlacement) error {
	if !p.Worktree && (p.Branch != "" || p.Revision != "") {
		return &inference.InputError{Field: "placement", Message: "branch and revision require a new worktree"}
	}
	return nil
}

func (rt *Runtime) provisionSessionCheckout(ctx context.Context, project, machine string, placement SessionPlacement) (string, error) {
	id, _, err := rt.selectSessionMachine(ctx, machine)
	if err != nil {
		return "", err
	}
	if id != "" {
		return "", machineInput("paired Computer sessions cannot provision a local worktree")
	}
	created, err := rt.createWorkspace(ctx, placement.Revision, placement.Branch)
	if err != nil {
		return "", err
	}
	options := rt.opt
	options.Workspace = created.Path
	if _, err := New(options).AttachToProject(ctx, project); err != nil {
		return "", fmt.Errorf("attach created checkout %s: %w", created.Path, err)
	}
	return created.Path, nil
}

func (rt *Runtime) runPlaced(ctx context.Context, req Request, limited bool, trigger string, emit func(Event)) (inference.Result, error) {
	store, origin, err := rt.openHistory(ctx)
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { _ = store.Close() }()
	release, err := store.LockAssignmentPlacement(ctx, fmt.Sprintf("%x", sha256.Sum256([]byte(requestid.Key(ctx, req.RequestID)))))
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { release() }()
	req.launchChoice = fmt.Sprintf("worktree %q %q %q", origin, req.Placement.Revision, req.Placement.Branch)
	req.placedSession = true
	checkout, err := store.RequestedWorkspace(ctx, req.RequestID)
	if err != nil {
		return inference.Result{}, err
	}
	if checkout != "" {
		d := admission{Request: req, limited: limited, assistantTriggerID: trigger}
		if _, readErr := d.readAttachments(); readErr != nil {
			return inference.Result{}, readErr
		}
		err = store.Duplicate(ctx, history.Binding{Workspace: checkout, Endpoint: req.Model.Endpoint}, "", req.Prompt, d.historyOptions())
		if err != nil {
			return inference.Result{}, beginError(err, d)
		}
		return inference.Result{}, history.ErrConflict
	}
	project, err := store.WorkspaceProject(ctx, origin)
	if err != nil {
		return inference.Result{}, err
	}
	checkout, err = rt.provisionSessionCheckout(ctx, project.ID, req.Machine, req.Placement)
	if err != nil {
		return inference.Result{}, err
	}
	options := rt.opt
	options.Workspace = checkout
	return New(options).runDurable(ctx, req, limited, trigger, func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" {
			release()
			release = func() {}
		}
		emit(e)
	})
}

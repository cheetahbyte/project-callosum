package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// ErrCheckoutUnavailable refuses a checkout that is missing, was replaced or
// does not belong to the project. Nothing was started elsewhere instead.
var ErrCheckoutUnavailable = errors.New("this workspace is unavailable")

// The states of a session whose latest run has not ended.
const (
	SessionLive    = "live"
	SessionWaiting = "waiting"
)

type (
	// ProjectOverview lists the sessions and workspaces of one project.
	// ProjectID is empty for a folder that is not attached to a project.
	ProjectOverview struct {
		Version    int               `json:"version"`
		ProjectID  string            `json:"project_id,omitempty"`
		Name       string            `json:"name"`
		Workspaces []ProjectCheckout `json:"workspaces"`
		Sessions   []OverviewSession `json:"sessions"`
		Next       string            `json:"next,omitempty"` // continues the sessions as OverviewOptions.After
	}
	// ProjectCheckout is one exact checkout. Branch is empty at a detached
	// commit, and Commit too outside Git. Unavailable says why it cannot be
	// worked in. Identity tells the directory from a later one at its path.
	ProjectCheckout struct {
		Path        string `json:"path"`
		Branch      string `json:"branch,omitempty"`
		Commit      string `json:"commit,omitempty"`
		Identity    string `json:"identity,omitempty"`
		Unavailable string `json:"unavailable,omitempty"`
		Sessions    int    `json:"sessions"`
	}
	// OverviewSession is a conversation with its recorded checkout. Status is
	// SessionLive, SessionWaiting or empty.
	OverviewSession struct {
		ThreadItem
		Status   string          `json:"status,omitempty"`
		Checkout ProjectCheckout `json:"checkout"`
	}
	// OverviewOptions selects sessions. Workspace is an exact listed path, and
	// a zero Limit returns every session.
	OverviewOptions struct {
		Workspace string
		After     string
		Limit     int
	}
)

// ReadProjectOverview reads the project of this workspace, which may itself be
// missing. It changes nothing and contacts no model.
func (rt *Runtime) ReadProjectOverview(ctx context.Context, opt OverviewOptions) (ProjectOverview, error) {
	view := ProjectOverview{Version: ReadVersion, Workspaces: []ProjectCheckout{}, Sessions: []OverviewSession{}}
	after, err := parseOverviewPage(opt)
	if err != nil {
		return view, err
	}
	questions, err := rt.ReadUserQuestions(ctx)
	if err != nil {
		return view, err
	}
	waiting := map[string]bool{}
	for _, q := range questions.Questions {
		waiting[q.ConversationID], waiting[q.CodingConversationID] = true, true
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return view, err
	}
	defer func() { _ = store.Close() }()
	project, checkouts, err := rt.projectCheckouts(ctx, store)
	if err != nil {
		return view, err
	}
	view.ProjectID, view.Name = project.ID, cmp.Or(project.Name, workspace.ProjectName(ctx, checkouts[0].Path))
	for _, checkout := range checkouts {
		rows, listErr := store.ProjectSessions(ctx, checkout.Path)
		if listErr != nil {
			return view, listErr
		}
		checkout.Sessions = len(rows)
		view.Workspaces = append(view.Workspaces, checkout)
		if opt.Workspace != "" && opt.Workspace != checkout.Path {
			continue
		}
		for _, row := range rows {
			session := OverviewSession{ThreadItem: threadItem(row.ThreadPrompt, checkout.Path), Checkout: checkout}
			switch {
			case row.Live && waiting[row.ID]:
				session.Status = SessionWaiting
			case row.Live:
				session.Status = SessionLive
			}
			if after == nil || newestFirst(session.ThreadItem, *after) > 0 {
				view.Sessions = append(view.Sessions, session)
			}
		}
	}
	slices.SortFunc(view.Sessions, func(a, b OverviewSession) int { return newestFirst(a.ThreadItem, b.ThreadItem) })
	if opt.Limit > 0 && len(view.Sessions) > opt.Limit {
		view.Sessions = view.Sessions[:opt.Limit]
		last := view.Sessions[opt.Limit-1]
		view.Next = fmt.Sprintf("%d-%s", last.Updated.UnixNano(), last.ID)
	}
	return view, ctx.Err()
}

// CheckProjectCheckout returns path as it is now, or ErrCheckoutUnavailable
// with the reason. A set identity must be the one listed before.
func (rt *Runtime) CheckProjectCheckout(ctx context.Context, path, identity string) (ProjectCheckout, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return ProjectCheckout{}, err
	}
	defer func() { _ = store.Close() }()
	_, checkouts, err := rt.projectCheckouts(ctx, store)
	if err != nil {
		return ProjectCheckout{}, err
	}
	i := slices.IndexFunc(checkouts, func(c ProjectCheckout) bool { return c.Path == path })
	if i < 0 {
		return ProjectCheckout{}, fmt.Errorf("%w: %s does not belong to this project", ErrCheckoutUnavailable, path)
	}
	checkout := checkouts[i]
	if checkout.Unavailable == "" && identity != "" && checkout.Identity != identity {
		checkout = ProjectCheckout{Path: path, Unavailable: "the folder was replaced since it was listed"}
	}
	if checkout.Unavailable != "" {
		return checkout, fmt.Errorf("%w: %s: %s", ErrCheckoutUnavailable, path, checkout.Unavailable)
	}
	return checkout, nil
}

// projectCheckouts lists this workspace first, then those attached to its
// project, then the other worktrees of their repositories.
func (rt *Runtime) projectCheckouts(ctx context.Context, store *history.Store) (Project, []ProjectCheckout, error) {
	if !filepath.IsAbs(rt.opt.Workspace) {
		return Project{}, nil, ErrWorkspaceUnresolved
	}
	here, err := rt.canonicalWorkspace()
	if err != nil {
		here = filepath.Clean(rt.opt.Workspace)
	}
	retired, err := retiredPaths(ctx, store, here)
	if err != nil {
		return Project{}, nil, err
	}
	project, err := store.WorkspaceProject(ctx, here)
	if errors.Is(err, history.ErrNoProject) {
		family, inspectErr := inspectCheckouts(ctx, append([]string{here}, retired...))
		if inspectErr != nil {
			return Project{}, nil, inspectErr
		}
		for _, checkout := range family[1:] {
			if project, err = store.WorkspaceProject(ctx, checkout.Path); !errors.Is(err, history.ErrNoProject) {
				break
			}
		}
		if errors.Is(err, history.ErrNoProject) {
			return Project{}, family, nil
		}
	}
	if err != nil {
		return Project{}, nil, err
	}
	view, err := store.ViewProject(ctx, project.ID)
	if err != nil {
		return Project{}, nil, err
	}
	seeds := []string{here}
	for _, attached := range view.Workspaces {
		if attached.Workspace != here {
			seeds = append(seeds, attached.Workspace)
		}
	}
	for _, path := range retired {
		if !slices.Contains(seeds, path) {
			seeds = append(seeds, path)
		}
	}
	checkouts, err := inspectCheckouts(ctx, seeds)
	return project, checkouts, err
}

func newestFirst(a, b ThreadItem) int {
	return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.ID, b.ID))
}

func parseOverviewPage(opt OverviewOptions) (*ThreadItem, error) {
	if opt.Limit < 0 {
		return nil, &inference.InputError{Field: "limit", Message: "must not be negative"}
	}
	if opt.After == "" {
		return nil, nil
	}
	at, id, ok := strings.Cut(opt.After, "-")
	nanos, err := strconv.ParseInt(at, 10, 64)
	if !ok || err != nil {
		return nil, &inference.InputError{Field: "after", Message: "is not a page of this list"}
	}
	return &ThreadItem{ID: id, Updated: time.Unix(0, nanos)}, nil
}

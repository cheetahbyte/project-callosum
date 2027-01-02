package runtime

import (
	"context"
	"math"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

type PagedOperation = history.PagedOperation

func (rt *Runtime) ReadOperationsPage(ctx context.Context, runID string, after int64, limit int) ([]PagedOperation, bool, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = store.Close() }()
	return store.OperationsPage(ctx, runID, after, limit)
}

// ThreadsPageView is a page of one checkout's conversations. Next continues it
// as the position before, and is zero at the end. A page can be shorter than
// asked for, even empty, and still have a Next.
type ThreadsPageView struct {
	Version int                 `json:"version"`
	Threads []ProjectThreadItem `json:"threads"`
	Next    int64               `json:"next,omitempty"`
}

func (rt *Runtime) ReadThreadsPage(ctx context.Context, root string, before int64, limit int) (ThreadsPageView, error) {
	view := ThreadsPageView{Version: ReadVersion, Threads: []ProjectThreadItem{}}
	if before == 0 {
		before = math.MaxInt64
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return view, err
	}
	defer func() { _ = store.Close() }()
	rows, more, err := store.ThreadsPage(ctx, root, before, limit)
	if err != nil || len(rows) == 0 {
		return view, err
	}
	parents, err := store.SideChatParents(ctx, root)
	if err != nil {
		return view, err
	}
	label := labelProject(ctx, store, root)
	for _, row := range rows {
		owner, ownerErr := store.AssistantChatOwner(ctx, row.ID)
		if ownerErr != nil {
			return view, ownerErr
		}
		if owner != "" {
			continue
		}
		item, readErr := listedThread(ctx, store, row.ThreadPrompt, root)
		if readErr != nil {
			return view, readErr
		}
		item.SideOf = parents[row.ID]
		view.Threads = append(view.Threads, ProjectThreadItem{ThreadItem: item, Project: label.name, ProjectID: label.id})
	}
	if more {
		view.Next = rows[len(rows)-1].Activity
	}
	return view, ctx.Err()
}

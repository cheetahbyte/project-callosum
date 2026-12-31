package runtime

import (
	"context"
	"math"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// PagedOperation is one tool operation of a run in a page.
type PagedOperation = history.PagedOperation

// ReadOperationsPage lists at most limit tool operations of an exact run after
// the one with sequence number after, in the order they started, and whether
// more follow.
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

// ReadThreadsPage lists the conversations of exactly the checkout at root, most
// recently active first, from the position before, or the start when it is zero.
// As in ReadProjectThreads, main chats of assistants are left out. Limit counts
// the conversations looked at.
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
	name := workspace.ProjectName(ctx, root)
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
		view.Threads = append(view.Threads, ProjectThreadItem{ThreadItem: item, Project: name})
	}
	if more {
		view.Next = rows[len(rows)-1].Activity
	}
	return view, ctx.Err()
}

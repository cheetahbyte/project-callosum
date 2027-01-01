package runtime

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const maxProjectThreads = 100

type ProjectThreadsView struct {
	Version int                 `json:"version"`
	Threads []ProjectThreadItem `json:"threads"`
}

type ProjectThreadItem struct {
	ThreadItem
	Project string `json:"project"`
}

func (rt *Runtime) ReadProjectThreads(ctx context.Context) (ProjectThreadsView, error) {
	view := ProjectThreadsView{Version: ReadVersion, Threads: []ProjectThreadItem{}}
	assistants, err := rt.ReadAssistants(ctx)
	if err != nil {
		return view, err
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return view, err
	}
	defer func() { _ = store.Close() }()
	mainChats := map[string]bool{}
	for _, a := range assistants.Assistants {
		id, _, targetErr := store.AssistantChatTarget(ctx, a.ID)
		if targetErr != nil {
			return view, targetErr
		}
		mainChats[id] = true
	}
	roots, err := store.ListConversationWorkspaces(ctx)
	if err != nil {
		return view, err
	}
	for _, root := range roots {
		rows, listErr := store.ListThreadPrompts(ctx, root)
		if listErr != nil {
			return view, listErr
		}
		for _, row := range rows {
			if !mainChats[row.ID] {
				item, readErr := listedThread(ctx, store, row, root)
				if readErr != nil {
					return view, readErr
				}
				view.Threads = append(view.Threads, ProjectThreadItem{ThreadItem: item})
			}
		}
	}
	slices.SortFunc(view.Threads, func(a, b ProjectThreadItem) int {
		return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.ID, b.ID))
	})
	view.Threads = view.Threads[:min(len(view.Threads), maxProjectThreads)]
	names := projectNames(ctx, store, view.Threads)
	for i := range view.Threads {
		view.Threads[i].Project = names[view.Threads[i].Workspace]
	}
	return view, ctx.Err()
}

func projectNames(ctx context.Context, store *history.Store, threads []ProjectThreadItem) map[string]string {
	const maxProbes = 8
	names := map[string]string{}
	var mu sync.Mutex
	var probes sync.WaitGroup
	slots := make(chan struct{}, maxProbes)
	seen := map[string]bool{}
	for _, t := range threads {
		if seen[t.Workspace] {
			continue
		}
		seen[t.Workspace] = true
		slots <- struct{}{}
		probes.Go(func() {
			defer func() { <-slots }()
			name := projectName(ctx, store, t.Workspace)
			mu.Lock()
			defer mu.Unlock()
			names[t.Workspace] = name
		})
	}
	probes.Wait()
	return names
}

func projectName(ctx context.Context, store *history.Store, dir string) string {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return workspace.ProjectName(ctx, dir)
	}
	if p, err := store.WorkspaceProject(ctx, dir); err == nil {
		return p.Name
	}
	if filepath.Base(filepath.Dir(dir)) == workspacesDir {
		return ""
	}
	return filepath.Base(dir)
}

func (rt *Runtime) ReadAnyConversation(ctx context.Context, id string) (ConversationView, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return ConversationView{}, err
	}
	defer func() { _ = store.Close() }()
	root, _, err := store.ConversationPlacement(ctx, id)
	if err != nil {
		return ConversationView{}, err
	}
	return readConversation(ctx, store, root, id)
}

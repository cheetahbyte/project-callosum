package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	Project   string `json:"project"`
	ProjectID string `json:"project_id,omitempty"`

	ProjectPath string `json:"project_path,omitempty"`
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
	labels := projectLabels(ctx, store, view.Threads)
	for i := range view.Threads {
		label := labels[view.Threads[i].Workspace]
		view.Threads[i].Project, view.Threads[i].ProjectID, view.Threads[i].ProjectPath = label.name, label.id, label.root
	}
	return view, ctx.Err()
}

type projectLabel struct{ id, name, root string }

func projectLabels(ctx context.Context, store *history.Store, threads []ProjectThreadItem) map[string]projectLabel {
	const maxProbes = 8
	labels := map[string]projectLabel{}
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
			label := labelProject(ctx, store, t.Workspace)
			mu.Lock()
			defer mu.Unlock()
			labels[t.Workspace] = label
		})
	}
	probes.Wait()
	return labels
}

func labelProject(ctx context.Context, store *history.Store, dir string) projectLabel {
	managed := filepath.Base(filepath.Dir(dir)) == workspacesDir
	p, err := store.WorkspaceProject(ctx, dir)
	if err == nil && !managed {
		root := workspace.ProjectRoot(ctx, dir)
		if at, rootErr := store.WorkspaceProject(ctx, root); rootErr != nil || at.ID != p.ID {
			root = dir
		}
		return projectLabel{id: p.ID, name: p.Name, root: root}
	}
	root := dir
	if _, statErr := os.Stat(dir); !errors.Is(statErr, fs.ErrNotExist) {
		root = workspace.ProjectRoot(ctx, dir)
	} else if managed {
		return projectLabel{id: p.ID, name: p.Name}
	}
	if err != nil {
		p, err = store.WorkspaceProject(ctx, root)
	}
	if err == nil {
		return projectLabel{id: p.ID, name: p.Name, root: root}
	}
	sum := sha256.Sum256([]byte(root))
	return projectLabel{id: "dir-" + hex.EncodeToString(sum[:8]), name: filepath.Base(root), root: root}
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

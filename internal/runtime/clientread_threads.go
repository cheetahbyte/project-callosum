package runtime

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// ThreadsView lists the top-level conversations of the local checkout family.
type ThreadsView struct {
	Version int          `json:"version"`
	Threads []ThreadItem `json:"threads"`
}

// ThreadItem summarizes one conversation in its original checkout.
type ThreadItem struct {
	Progress      RunProgress `json:"progress,omitzero"`
	ID            string      `json:"id"`
	Workspace     string      `json:"workspace"`
	Title         string      `json:"title"`
	OriginalTitle string      `json:"original_title,omitempty"`
	State         string      `json:"state"`
	Updated       time.Time   `json:"updated"`
	SideOf        string      `json:"side_of,omitempty"` // the conversation a side chat was opened beside, from ReadThreads
}

// ReadThreads lists saved threads, newest first.
func (rt *Runtime) ReadThreads(ctx context.Context) (ThreadsView, error) {
	store, dir, err := rt.openHistory(ctx)
	if err != nil {
		return ThreadsView{}, err
	}
	defer func() { _ = store.Close() }()
	view := ThreadsView{Version: ReadVersion, Threads: []ThreadItem{}}
	workspaces, err := store.ListConversationWorkspaces(ctx)
	if err != nil {
		return ThreadsView{}, err
	}
	if len(workspaces) == 0 {
		return view, nil
	}
	known := make(map[string]bool, len(workspaces))
	for _, ws := range workspaces {
		known[ws] = true
	}
	roots, err := workspace.CheckoutFamilyMatching(ctx, dir, func(root string) bool {
		return known[root]
	})
	if err != nil {
		return ThreadsView{}, err
	}
	retired, err := retiredPaths(ctx, store, dir)
	if err != nil {
		return ThreadsView{}, err
	}
	for _, path := range retired {
		if !slices.Contains(roots, path) {
			roots = append(roots, path)
		}
	}
	for _, root := range roots {
		rows, err := store.ListThreadPrompts(ctx, root)
		if err != nil {
			return ThreadsView{}, err
		}
		parents, err := store.SideChatParents(ctx, root)
		if err != nil {
			return ThreadsView{}, err
		}
		for _, row := range rows {
			item, readErr := listedThread(ctx, store, row, root)
			if readErr != nil {
				return ThreadsView{}, readErr
			}
			item.SideOf = parents[row.ID]
			view.Threads = append(view.Threads, item)
		}
	}
	slices.SortFunc(view.Threads, func(a, b ThreadItem) int {
		return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.ID, b.ID))
	})
	return view, nil
}

func listedThread(ctx context.Context, store *history.Store, row history.ThreadPrompt, root string) (ThreadItem, error) {
	item := threadItem(row, root)
	if item.State != OutcomeUnfinished {
		return item, nil
	}
	id, err := store.LiveRun(ctx, root, item.ID)
	if err != nil || id == "" {
		return item, err
	}
	p, err := readRunProgress(ctx, store, id)
	if err == nil {
		item.Progress = *p
	}
	return item, err
}

func threadItem(row history.ThreadPrompt, root string) ThreadItem {
	prompt := row.FirstPrompt
	if row.AssignmentID != "" {
		prompt = assignmentTitle(prompt, row.AssignmentID)
	}
	item := ThreadItem{ID: row.ID, Workspace: root, Title: row.Name, State: row.State, Updated: row.Updated.UTC()}
	if item.Title == "" {
		item.Title = threadTitle(prompt)
		if row.GeneratedTitle != "" {
			item.OriginalTitle, item.Title = item.Title, row.GeneratedTitle
		}
	}
	return item
}

func threadTitle(prompt string) string {
	const maxTitleRunes = 80
	var title [maxTitleRunes]rune
	n := 0
	space := false
	for _, r := range prompt {
		if r == '\n' && n != 0 {
			break
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			space = n != 0
			continue
		}
		// Only a non-separator can prove that the normalized title is too long.
		if n == maxTitleRunes || (space && n == maxTitleRunes-1) {
			return strings.TrimSpace(string(title[:maxTitleRunes-1])) + "…"
		}
		if space {
			title[n] = ' '
			n++
			space = false
		}
		title[n] = r
		n++
	}
	if n == 0 {
		return "Untitled conversation"
	}
	return string(title[:n])
}

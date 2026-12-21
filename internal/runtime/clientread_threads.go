package runtime

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// ThreadsView lists the top-level conversations of the local checkout family.
type ThreadsView struct {
	Version int          `json:"version"`
	Threads []ThreadItem `json:"threads"`
}

// ThreadItem summarizes one conversation in its original checkout.
type ThreadItem struct {
	ID        string    `json:"id"`
	Workspace string    `json:"workspace"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	Updated   time.Time `json:"updated"`
}

// ReadThreads lists saved threads, newest first.
func (rt *Runtime) ReadThreads(ctx context.Context) (ThreadsView, error) {
	store, dir, err := rt.openHistory(ctx)
	if err != nil {
		return ThreadsView{}, err
	}
	defer func() { _ = store.Close() }()
	roots, err := workspace.CheckoutFamily(ctx, dir)
	if err != nil {
		return ThreadsView{}, err
	}
	view := ThreadsView{Version: ReadVersion, Threads: []ThreadItem{}}
	for _, root := range roots {
		rows, err := store.ListThreadPrompts(ctx, root)
		if err != nil {
			return ThreadsView{}, err
		}
		for _, row := range rows {
			prompt := row.FirstPrompt
			if row.AssignmentID != "" {
				prompt = assignmentInstruction(prompt, row.AssignmentID)
			}
			view.Threads = append(view.Threads, ThreadItem{
				ID: row.ID, Workspace: root, Title: threadTitle(prompt), State: row.State, Updated: row.Updated.UTC(),
			})
		}
	}
	slices.SortFunc(view.Threads, func(a, b ThreadItem) int {
		return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.ID, b.ID))
	})
	return view, nil
}

func threadTitle(prompt string) string {
	const maxTitleRunes = 80
	for line := range strings.SplitSeq(prompt, "\n") {
		words := strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
		if len(words) == 0 {
			continue
		}
		title := []rune(strings.Join(words, " "))
		if len(title) > maxTitleRunes {
			return strings.TrimSpace(string(title[:maxTitleRunes-1])) + "…"
		}
		return string(title)
	}
	return "Untitled conversation"
}

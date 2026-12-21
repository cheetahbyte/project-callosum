package runtime

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// InboxItem is a metadata-only link to the latest trigger of a responsibility.
// A trigger without an accepted run has no run or conversation ID and an
// outcome of "not_accepted". Otherwise Outcome and Live reflect shared history.
type InboxItem struct {
	AssistantID, AssistantName, ResponsibilityID string
	TriggerID, RunID, ConversationID             string
	TriggeredAt                                  time.Time
	Outcome                                      string
	Live                                         bool
}

// AssistantInbox returns the latest recorded trigger of each responsibility in
// this runtime's workspace, including ended responsibilities. It orders work
// newest first (descending trigger ID for equal timestamps). It starts nothing
// and neither returns private work content nor contacts a model.
func (rt *Runtime) AssistantInbox(ctx context.Context) ([]InboxItem, error) {
	var items []InboxItem
	err := rt.withHistory(ctx, func(store *history.Store, workspace string) error {
		assistants, err := store.Assistants(ctx)
		if err != nil {
			return err
		}
		for _, a := range assistants {
			view, err := store.ViewAssistant(ctx, a.ID)
			if err != nil {
				return err
			}
			for _, r := range view.Responsibilities {
				if r.Workspace != workspace || len(r.Work) == 0 {
					continue
				}
				// The history view lists each responsibility's work by time, then ID.
				w := r.Work[len(r.Work)-1]
				outcome := w.Outcome
				if w.RunID == "" {
					outcome = "not_accepted"
				}
				items = append(items, InboxItem{
					AssistantID: a.ID, AssistantName: a.Name, ResponsibilityID: r.ID,
					TriggerID: w.ID, TriggeredAt: w.TriggeredAt.UTC(), RunID: w.RunID, ConversationID: w.ConversationID,
					Outcome: outcome, Live: w.Live,
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(items, func(a, b InboxItem) int {
		return cmp.Or(b.TriggeredAt.Compare(a.TriggeredAt), cmp.Compare(b.TriggerID, a.TriggerID))
	})
	return items, nil
}

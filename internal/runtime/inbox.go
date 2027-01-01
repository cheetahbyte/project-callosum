package runtime

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

type InboxItem struct {
	AssistantID, AssistantName, ResponsibilityID string
	TriggerID, RunID, ConversationID             string
	TriggeredAt                                  time.Time
	Outcome                                      string
	Live                                         bool
}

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

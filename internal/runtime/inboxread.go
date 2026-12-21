package runtime

import (
	"context"
	"time"
)

// InboxView is the metadata-only inbox for the current workspace.
type InboxView struct {
	Version int             `json:"version"`
	Items   []InboxReadItem `json:"items"`
}

// InboxReadItem links a responsibility's latest trigger to its saved work.
type InboxReadItem struct {
	AssistantID      string    `json:"assistant_id"`
	AssistantName    string    `json:"assistant_name"`
	ResponsibilityID string    `json:"responsibility_id"`
	TriggerID        string    `json:"trigger_id"`
	Triggered        time.Time `json:"triggered"`
	RunID            string    `json:"run_id"`
	ConversationID   string    `json:"conversation_id"`
	Outcome          string    `json:"outcome"`
	Live             bool      `json:"live"`
}

// ReadInbox returns the assistant inbox as a versioned client view.
func (rt *Runtime) ReadInbox(ctx context.Context) (InboxView, error) {
	rows, err := rt.AssistantInbox(ctx)
	if err != nil {
		return InboxView{}, err
	}
	view := InboxView{Version: ReadVersion, Items: make([]InboxReadItem, len(rows))}
	for i, row := range rows {
		view.Items[i] = InboxReadItem{AssistantID: row.AssistantID, AssistantName: row.AssistantName, ResponsibilityID: row.ResponsibilityID, TriggerID: row.TriggerID, Triggered: row.TriggeredAt.UTC(), RunID: row.RunID, ConversationID: row.ConversationID, Outcome: row.Outcome, Live: row.Live}
	}
	return view, nil
}

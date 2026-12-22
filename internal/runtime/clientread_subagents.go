package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// SubagentItem describes a durable delegation, with its original brief and
// direct parent. A run without an outcome, recovery decision or live owner
// has status "unknown".
type SubagentItem struct {
	RunID       string `json:"run_id"`
	Name        string `json:"name"` // a friendly label, not unique
	ParentRunID string `json:"parent_run_id"`
	Brief       string `json:"brief"`
	Depth       int    `json:"depth"`
	Status      string `json:"status"`
	AgentID     string `json:"agent_id,omitempty"`
	Model       string `json:"model,omitempty"`
}

func readSubagents(ctx context.Context, store *history.Store, id string) ([]SubagentItem, error) {
	rows, err := store.ConversationDelegations(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]SubagentItem, len(rows))
	for i, r := range rows {
		id := r.AgentID
		if id == "" {
			id = r.RunID
		}
		out[i] = SubagentItem{
			RunID: r.RunID, Name: subagentName(id), ParentRunID: r.ParentRunID, Brief: r.Brief,
			Depth: r.Depth, Status: r.Status, AgentID: r.AgentID, Model: r.Model,
		}
	}
	return out, nil
}

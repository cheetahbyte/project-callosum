package runtime

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

type SubagentItem struct {
	RunID       string    `json:"run_id"`
	Name        string    `json:"name"`
	ParentRunID string    `json:"parent_run_id"`
	Brief       string    `json:"brief"`
	Depth       int       `json:"depth"`
	Status      string    `json:"status"`
	AgentID     string    `json:"agent_id,omitempty"`
	Model       string    `json:"model,omitempty"`
	StartedAt   time.Time `json:"started_at,omitzero"`
	Tokens      int64     `json:"tokens,omitempty"`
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
			StartedAt: r.StartedAt.UTC(), Tokens: r.Tokens,
		}
	}
	return out, nil
}

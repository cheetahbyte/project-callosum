package history

import (
	"context"
	"fmt"
)

// ConversationDelegation is a child admitted by a run of the conversation
// or by one of its descendants. It includes the saved brief, not the result.
type ConversationDelegation struct {
	RunID, ParentRunID, Brief, AgentID, Model, Status string
	Depth                                             int
}

// ConversationDelegations reads the roster for an exact, resolved conversation
// ID in parent-first order. It observes live locks but does not recover dead
// runs or change their recorded outcomes.
func (s *Store) ConversationDelegations(ctx context.Context, id string) ([]ConversationDelegation, error) {
	rows, err := s.q.ConversationDelegations(ctx, id)
	if err != nil {
		return nil, storageError("read conversation delegations", err)
	}
	out := make([]ConversationDelegation, 0, len(rows))
	for _, r := range rows {
		if !r.Brief.Valid {
			return nil, fmt.Errorf("history: delegation has no saved brief: %w", ErrStorage)
		}
		outcome, recovery := r.Outcome, r.Disposition
		live := false
		if !outcome.Valid && !recovery.Valid {
			live, err = s.live(r.ConversationID)
			if err != nil {
				return nil, err
			}
			// A finish or recovery may race the lock probe. Prefer any
			// newly recorded outcome over a transient liveness observation.
			current, err := s.q.RunOutcome(ctx, r.ChildRunID)
			if err != nil {
				return nil, storageError("read delegation outcome", err)
			}
			if len(current) == 1 {
				outcome, recovery = current[0].Outcome, current[0].Disposition
			} else {
				live = false
			}
		}
		status := "unknown"
		switch {
		case outcome.String == "completed", outcome.String == "failed", outcome.String == "cancelled":
			status = outcome.String
		case recovery.String == "interrupted", recovery.String == "stopped":
			status = recovery.String
		case !outcome.Valid && !recovery.Valid && live:
			status = "running"
		}
		out = append(out, ConversationDelegation{
			RunID: r.ChildRunID, ParentRunID: r.ParentRunID, Brief: r.Brief.String,
			Depth: int(r.Depth), Status: status, AgentID: r.AgentID, Model: r.Model,
		})
	}
	return out, nil
}

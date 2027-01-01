package history

import (
	"context"
	"fmt"
)

func (s *Store) RunReplies(ctx context.Context, runID string) ([]Reply, error) {
	rec, err := s.Inspect(ctx, runID)
	if err != nil {
		return nil, err
	}
	return loadReplies(ctx, s.q, rec.RunID, rec.Retained)
}

func (s *Store) HandoffRecord(ctx context.Context, workspace, id string) (string, HandoffSizes, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return "", HandoffSizes{}, err
	}
	saved, err := turns(ctx, s.q, id)
	if err != nil {
		return "", HandoffSizes{}, err
	}
	record, sizes := buildHandoff(id, saved)
	return record, sizes, nil
}

func (s *Store) ContextTarget(ctx context.Context, workspace, id string) (conversation, model string, window int, err error) {
	if conversation, err = s.resolve(ctx, workspace, id); err != nil {
		return "", "", 0, err
	}
	target, err := s.q.LatestConversationTarget(ctx, conversation)
	if err != nil {
		return "", "", 0, storageError("read conversation", err)
	}
	return conversation, target.Model, int(target.ContextWindow), nil
}

func (s *Store) LatestUsage(ctx context.Context, conversation string) (Usage, bool, error) {
	rows, err := s.q.LatestRequestUsage(ctx, conversation)
	if err != nil {
		return Usage{}, false, storageError("read request usage", err)
	}
	if len(rows) == 0 || !rows[0].InputTokens.Valid {
		return Usage{}, false, nil
	}
	return Usage{Input: intOf(rows[0].InputTokens), CacheRead: intOf(rows[0].CacheReadTokens), CacheWrite: intOf(rows[0].CacheWriteTokens)}, true, nil
}

func (s *Store) NamedMCPIntegrations(ctx context.Context, names []string) ([]MCPIntegration, error) {
	all, err := s.MCPIntegrations(ctx)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]MCPIntegration, len(all))
	for _, entry := range all {
		byName[entry.Name] = entry
	}
	out := make([]MCPIntegration, 0, len(names))
	for _, name := range names {
		entry, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrMCPIntegrationNotFound, name)
		}
		out = append(out, entry)
	}
	return out, nil
}

func (s *Store) LatestOutcome(ctx context.Context, workspace, id string) (run, outcome string, err error) {
	if id, err = s.resolve(ctx, workspace, id); err != nil {
		return "", "", err
	}
	if run, outcome, err = latestOutcome(ctx, s.q, id); err != nil {
		return "", "", storageError("read conversation", err)
	}
	return run, outcome, nil
}

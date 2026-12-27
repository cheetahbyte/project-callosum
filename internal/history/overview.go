package history

import "context"

// ProjectSession is a thread and whether its latest run is live.
type ProjectSession struct {
	ThreadPrompt
	Live bool
}

// ProjectSessions lists the threads of exactly workspace.
func (s *Store) ProjectSessions(ctx context.Context, workspace string) ([]ProjectSession, error) {
	rows, err := s.ListThreadPrompts(ctx, workspace)
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	unfinished := false
	for _, r := range rows {
		if r.State != OutcomeUnfinished {
			continue
		}
		unfinished = true
		if live[r.ID], err = s.live(r.ID); err != nil {
			return nil, err
		}
	}
	if unfinished {
		// A run may have settled just before its lock was checked.
		if rows, err = s.ListThreadPrompts(ctx, workspace); err != nil {
			return nil, err
		}
	}
	out := make([]ProjectSession, len(rows))
	for i, r := range rows {
		out[i] = ProjectSession{ThreadPrompt: r, Live: r.State == OutcomeUnfinished && live[r.ID]}
	}
	return out, nil
}

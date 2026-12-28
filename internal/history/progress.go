package history

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Progress is what a run is doing and when its work history last changed.
type Progress struct {
	Tool, Action   string
	Requesting     bool
	OperationSince time.Time
	LastActivity   time.Time
}

// RunProgress reads the progress of a run without changing it.
func (s *Store) RunProgress(ctx context.Context, run string) (Progress, error) {
	var p Progress
	err := s.readTx(ctx, "read run progress", func(q *sqldb.Queries) error {
		at, err := q.RunLastActivity(ctx, run)
		if err != nil {
			return err
		}
		p.LastActivity = time.Unix(0, at)
		ops, err := q.CurrentOperation(ctx, run)
		if err != nil {
			return err
		}
		if len(ops) > 0 {
			p.Tool, p.Action, p.OperationSince = ops[0].Tool, ops[0].Action.String, time.Unix(0, ops[0].StartedAt)
			return nil
		}
		requests, err := q.CurrentRequest(ctx, run)
		if err == nil && len(requests) > 0 {
			p.Requesting, p.OperationSince = true, time.Unix(0, requests[0])
		}
		return err
	})
	if err != nil {
		return Progress{}, err
	}
	return p, nil
}

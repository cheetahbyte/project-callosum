package history

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Progress identifies the latest activity and any operation still in flight.
type Progress struct {
	Tool, Action string
	Requesting   bool
	LastActivity time.Time
}

// RunProgress reads operation and request metadata from one snapshot.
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
			p.Tool, p.Action = ops[0].Tool, ops[0].Action.String
			return nil
		}
		requests, err := q.CurrentRequest(ctx, run)
		if err == nil && len(requests) > 0 {
			p.Requesting = true
		}
		return err
	})
	if err != nil {
		return Progress{}, err
	}
	return p, nil
}

package history

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// PagedOperation is an operation with its position in the run and the local
// file it changed, if any.
type PagedOperation struct {
	Seq         int64
	ChangedPath string
	OperationRecord
}

// OperationsPage lists at most limit operations of an exact run after seq, in
// the order they started, and whether more follow.
func (s *Store) OperationsPage(ctx context.Context, runID string, after int64, limit int) ([]PagedOperation, bool, error) {
	rows, err := s.q.ListOperationsPage(ctx, sqldb.ListOperationsPageParams{RunID: runID, After: after, PageSize: int64(limit) + 1})
	if err != nil {
		return nil, false, storageError("read tool operations", err)
	}
	more := len(rows) > limit
	rows = rows[:min(len(rows), limit)]
	out := make([]PagedOperation, len(rows))
	for i, r := range rows {
		out[i] = PagedOperation{Seq: r.Operation.Seq, ChangedPath: r.ChangedPath, OperationRecord: *operationRecord(r.Operation, false)}
	}
	return out, more, nil
}

// PagedThread is a thread with its position among recently active ones.
type PagedThread struct {
	Activity int64
	ThreadPrompt
}

// ThreadsPage lists at most limit threads of exactly workspace that were last
// active before the given position, most recent first, and whether more follow.
func (s *Store) ThreadsPage(ctx context.Context, workspace string, before int64, limit int) ([]PagedThread, bool, error) {
	rows, err := s.q.ListThreadPromptsPage(ctx, sqldb.ListThreadPromptsPageParams{Workspace: workspace, Before: before, PageSize: int64(limit) + 1})
	if err != nil {
		return nil, false, storageError("list threads", err)
	}
	more := len(rows) > limit
	rows = rows[:min(len(rows), limit)]
	out := make([]PagedThread, len(rows))
	for i, r := range rows {
		out[i] = PagedThread{Activity: r.Activity, ThreadPrompt: ThreadPrompt{
			Summary:        Summary{ID: r.ID, State: turnOutcome(r.Outcome, r.Disposition), Updated: time.Unix(0, r.UpdatedAt)},
			FirstPrompt:    r.FirstPrompt,
			Name:           r.Name,
			AssignmentID:   r.AssignmentID,
			GeneratedTitle: r.GeneratedTitle,
		}}
	}
	return out, more, nil
}

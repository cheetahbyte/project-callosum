package history

import (
	"context"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

const StatusUnreadable = "unreadable"

const TimelinePaths = 5

type TimelineRun struct {
	RunID, ConversationID string
	StartedAt, FinishedAt time.Time
	Status                string
	Live                  bool
	Tools                 bool
	SideKind              string
	DelegatedBy           string
	Changes, Unknown      int
	Paths                 []string
}

func (s *Store) Timeline(ctx context.Context, workspace string, limit int) (runs []TimelineRun, truncated bool, err error) {
	if workspace == "" || limit <= 0 {
		return nil, false, fmt.Errorf("history: timeline needs a workspace and a positive limit: %w", ErrInvalid)
	}
	rows, err := s.q.WorkspaceTimeline(ctx, sqldb.WorkspaceTimelineParams{Workspace: workspace, Limit: int64(limit) + 1})
	if err != nil {
		return nil, false, storageError("read timeline", err)
	}
	if truncated = len(rows) > limit; truncated {
		rows = rows[:limit]
	}
	liveConv := map[string]bool{}
	runs = make([]TimelineRun, len(rows))
	for i, r := range rows {
		run := TimelineRun{
			RunID: r.ID, ConversationID: r.ConversationID, StartedAt: time.Unix(0, r.StartedAt), FinishedAt: timeOf(r.FinishedAt),
			Status: turnOutcome(r.Outcome, r.Disposition), Tools: storedTools(r.Mode), SideKind: r.SideKind.String, DelegatedBy: r.ParentRunID.String,
			Changes: int(r.ChangeCount), Unknown: int(r.UnknownCount),
		}
		if r.Format > supportedFormat {
			run = TimelineRun{RunID: r.ID, ConversationID: r.ConversationID, StartedAt: run.StartedAt, Status: StatusUnreadable}
		}
		if run.Status == OutcomeUnfinished {
			live, seen := liveConv[r.ConversationID]
			if !seen {
				if live, err = s.live(r.ConversationID); err != nil {
					return nil, false, err
				}
				liveConv[r.ConversationID] = live
			}
			run.Live = live
		}
		if run.Changes > 0 {
			if run.Paths, err = s.q.RunChangedPaths(ctx, sqldb.RunChangedPathsParams{RunID: r.ID, Limit: TimelinePaths}); err != nil {
				return nil, false, storageError("read timeline", err)
			}
		}
		runs[i] = run
	}
	return runs, truncated, nil
}

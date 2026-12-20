package history

import (
	"context"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// StatusUnreadable is the status of a timeline run recorded in a newer
// format than this build reads. Its other fields are not filled.
const StatusUnreadable = "unreadable"

// TimelinePaths bounds the changed paths named by a TimelineRun.
const TimelinePaths = 5

// TimelineRun is one run of a workspace in its timeline, without the
// records Inspect reads.
type TimelineRun struct {
	RunID, ConversationID string
	StartedAt, FinishedAt time.Time // FinishedAt is zero while unfinished
	// Status is the run outcome, the recovery disposition once one is
	// recorded, OutcomeUnfinished, or StatusUnreadable.
	Status string
	// Live reports that the owning process still holds the conversation
	// of this unfinished, undecided run.
	Live  bool
	Tools bool // an agent run; false is a text-only run
	// SideKind is SideQuestion or SideFollowUp for a side run, else "".
	SideKind    string
	DelegatedBy string // the parent run of a delegated run, else ""
	// Changes counts the confirmed workspace changes of the run, Unknown
	// its operations whose effect is unknown or never settled, and Paths
	// names up to TimelinePaths of the changed paths, sorted.
	Changes, Unknown int
	Paths            []string
}

// Timeline returns the runs of workspace across all its conversations,
// most recently started first, at most limit of them. truncated reports
// that older runs exist. It reads no transcript text.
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

package history

import (
	"context"
	"database/sql"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ProjectChatSession is the accepted initial run of an assignment from a
// dedicated project chat turn, not the latest run in the assignment's conversation.
type ProjectChatSession struct {
	SourceRunID, ConversationID, RunID, Outcome string
}

// ProjectChatSessions returns accepted sessions for the exact chat conversation
// and workspace, newest source turn first. A negative limit returns all sessions.
// Attribution is historical: removing an agent does not erase its past work.
func (s *Store) ProjectChatSessions(ctx context.Context, workspace, conversation string, limit int) ([]ProjectChatSession, error) {
	if conversation == "" {
		return nil, nil
	}
	rows, err := s.q.ProjectChatSessions(ctx, sqldb.ProjectChatSessionsParams{
		Workspace: workspace, Conversation: nullString(conversation), MaxSessions: int64(limit),
	})
	if err != nil {
		return nil, storageError("read project chat sessions", err)
	}
	out := make([]ProjectChatSession, 0, len(rows))
	for _, r := range rows {
		outcome := projectSessionOutcome(r.Outcome, r.Disposition, false)
		if !r.Outcome.Valid && !r.Disposition.Valid {
			live, err := s.live(r.ConversationID)
			if err != nil {
				return nil, err
			}
			// Settlement may have raced the lock check; re-read before reporting liveness.
			current, err := s.q.RunOutcome(ctx, r.RunID)
			if err != nil {
				return nil, storageError("read project session outcome", err)
			}
			if len(current) == 1 {
				outcome = projectSessionOutcome(current[0].Outcome, current[0].Disposition, live)
			}
		}
		out = append(out, ProjectChatSession{SourceRunID: r.SourceRunID, ConversationID: r.ConversationID, RunID: r.RunID, Outcome: outcome})
	}
	return out, nil
}

func projectSessionOutcome(outcome, recovery sql.NullString, live bool) string {
	switch outcome.String {
	case "completed", "failed", "cancelled":
		return outcome.String
	}
	if !outcome.Valid && !recovery.Valid && live {
		return "running"
	}
	return "unknown"
}

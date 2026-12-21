package history

import (
	"context"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Errors returned when an assistant is archived or still in use.
var (
	ErrAssistantArchived = errors.New("the assistant is archived; its name remains reserved")
	ErrAssistantInUse    = errors.New("the assistant still has active dependencies")
)

// RemoveAssistant archives name without changing any of its dependencies.
// All admission checks and the archive run under the store's writer lock.
func (s *Store) RemoveAssistant(ctx context.Context, name string) (Assistant, error) {
	var a Assistant
	err := s.writeTx(ctx, "archive assistant", func(q *sqldb.Queries, now int64) error {
		rows, err := q.AssistantByName(ctx, name)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return refuse(ErrAssistantNotFound)
		}
		row := rows[0]
		if row.ArchivedAt.Valid {
			return refuse(ErrAssistantArchived)
		}
		if err := s.checkAssistantRemoval(ctx, q, row.ID); err != nil {
			return err
		}
		a = assistantOf(row)
		return q.ArchiveAssistant(ctx, sqldb.ArchiveAssistantParams{ArchivedAt: nullInt(&now), ID: row.ID})
	})
	if err != nil {
		return Assistant{}, err
	}
	return a, nil
}

func (s *Store) checkAssistantRemoval(ctx context.Context, q *sqldb.Queries, id string) error {
	responsibilities, err := q.AssistantOpenResponsibility(ctx, id)
	if err != nil {
		return err
	}
	if len(responsibilities) > 0 {
		r := responsibilities[0]
		return refuse(fmt.Errorf("%w: run `callosum assistant end %s` from workspace %q, then retry", ErrAssistantInUse, r.ID, r.Workspace))
	}
	projects, err := q.AssistantActiveProject(ctx, id)
	if err != nil {
		return err
	}
	if len(projects) > 0 {
		return refuse(fmt.Errorf("%w: run `callosum project agent remove -- NAME` with this assistant's name from a checkout of project %q, then retry", ErrAssistantInUse, projects[0]))
	}
	runs, err := q.AssistantUnsettledRuns(ctx, id)
	if err != nil {
		return err
	}
	for _, r := range runs {
		live, err := s.live(r.ConversationID)
		if err != nil {
			return err
		}
		if live {
			return refuse(fmt.Errorf("%w: wait for run %s to finish or stop it, then retry", ErrAssistantInUse, r.ID))
		}
	}
	return nil
}

func getActiveAssistant(ctx context.Context, q *sqldb.Queries, id string) (Assistant, error) {
	rows, err := q.GetAssistant(ctx, id)
	if err != nil {
		return Assistant{}, err
	}
	if len(rows) == 0 {
		return Assistant{}, refuse(ErrAssistantNotFound)
	}
	if rows[0].ArchivedAt.Valid {
		return Assistant{}, refuse(ErrAssistantArchived)
	}
	return assistantOf(rows[0]), nil
}

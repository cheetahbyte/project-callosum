package history

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrRepeatInactive means an occurrence was disabled or overtaken before admission.
var ErrRepeatInactive = errors.New("history: repeat occurrence is no longer active")

// RepeatSchedule is one active schedule. Generation identifies a particular
// enablement, even if an identical interval is later enabled again.
type RepeatSchedule struct {
	ResponsibilityID          string
	Generation                string
	Every, Timeout            time.Duration
	NextAt                    time.Time
	LastTriggerID, LastStatus string
}

// SaveRepeat enables a schedule or returns the existing identical one.
func (s *Store) SaveRepeat(ctx context.Context, workspace, id string, every, timeout time.Duration, clock func() time.Time) (RepeatSchedule, error) {
	var saved RepeatSchedule
	err := s.writeTx(ctx, "save repeat", func(q *sqldb.Queries, _ int64) error {
		if _, err := activeResponsibility(ctx, q, workspace, id); err != nil {
			return err
		}
		rows, err := listRepeats(ctx, q, workspace, id)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			saved = rows[0]
			if saved.Every != every || saved.Timeout != timeout {
				return refuse(fmt.Errorf("history: responsibility already repeats with different settings; unrepeat it first: %w", ErrInvalid))
			}
			return nil
		}
		saved = RepeatSchedule{ResponsibilityID: id, Generation: s.newID(), Every: every, Timeout: timeout, NextAt: clock().Add(every).UTC()}
		return q.InsertRepeat(ctx, sqldb.InsertRepeatParams{
			ResponsibilityID: id, Generation: saved.Generation, EveryNs: int64(every), TimeoutNs: int64(timeout), NextAt: saved.NextAt.UnixNano(),
		})
	})
	if err != nil {
		return RepeatSchedule{}, err
	}
	return saved, nil
}

// AdvanceRepeat consumes the candidate only if it is still the next slot of
// the same schedule. A slot due when this owner started, or late by an
// entire interval, advances without work. A claimed slot creates an
// unaccepted work receipt in the same commit, so its ID cannot be replayed.
// A blank status indicates the candidate was stale and nothing changed.
func (s *Store) AdvanceRepeat(ctx context.Context, row RepeatSchedule, clock func() time.Time, triggerID, requestID, skip string) (string, error) {
	var status string
	err := s.writeTx(ctx, "advance repeat", func(q *sqldb.Queries, _ int64) error {
		now := clock()
		if now.Before(row.NextAt) {
			return nil
		}
		late := now.Sub(row.NextAt)
		decision, id := "pending", triggerID
		switch {
		case skip != "":
			decision, id = skip, ""
		case late >= row.Every:
			decision, id = "skipped", ""
		}
		n, err := q.AdvanceRepeat(ctx, sqldb.AdvanceRepeatParams{
			AdvancedAt: now.Add(row.Every - late%row.Every).UnixNano(), LastTriggerID: id, LastStatus: decision,
			ResponsibilityID: row.ResponsibilityID, Generation: row.Generation, ExpectedAt: row.NextAt.UnixNano(),
		})
		if err != nil || n == 0 {
			return err
		}
		if id != "" {
			if err := q.InsertRepeatWork(ctx, sqldb.InsertRepeatWorkParams{
				TriggerID: id, RequestID: requestID, TriggeredAt: now.UnixNano(), ResponsibilityID: row.ResponsibilityID,
			}); err != nil {
				return err
			}
		}
		status = decision
		return nil
	})
	return status, err
}

// SettleRepeat records the disposition of an unaccepted occurrence only
// if the schedule is still enabled and this is still the last attempt.
func (s *Store) SettleRepeat(ctx context.Context, id, triggerID, status string) error {
	return s.writeTx(ctx, "settle repeat", func(q *sqldb.Queries, _ int64) error {
		return q.SettleRepeat(ctx, sqldb.SettleRepeatParams{LastStatus: status, ResponsibilityID: id, LastTriggerID: triggerID})
	})
}

func repeatAdmission(ctx context.Context, q *sqldb.Queries, id, triggerID string) error {
	rows, err := q.GetRepeat(ctx, id)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].LastTriggerID != triggerID || rows[0].LastStatus != "pending" {
		return refuse(ErrRepeatInactive)
	}
	return nil
}

// DropRepeat disables the schedule without modifying previous work.
func (s *Store) DropRepeat(ctx context.Context, workspace, id string) error {
	return s.writeTx(ctx, "drop repeat", func(q *sqldb.Queries, _ int64) error {
		if _, err := activeResponsibility(ctx, q, workspace, id); err != nil {
			return err
		}
		return q.DeleteRepeat(ctx, id)
	})
}

// Repeats reads the checkout’s active schedules, soonest due first.
func (s *Store) Repeats(ctx context.Context, workspace string) ([]RepeatSchedule, error) {
	return listRepeats(ctx, s.q, workspace, "")
}

func listRepeats(ctx context.Context, q *sqldb.Queries, workspace, id string) ([]RepeatSchedule, error) {
	rows, err := q.ListRepeats(ctx, sqldb.ListRepeatsParams{Workspace: workspace, ResponsibilityID: id})
	if err != nil {
		return nil, storageError("list repeats", err)
	}
	out := make([]RepeatSchedule, len(rows))
	for i, row := range rows {
		out[i] = RepeatSchedule{
			ResponsibilityID: row.ResponsibilityID, Generation: row.Generation,
			Every: time.Duration(row.EveryNs), Timeout: time.Duration(row.TimeoutNs), NextAt: time.Unix(0, row.NextAt).UTC(),
			LastTriggerID: row.LastTriggerID, LastStatus: row.LastStatus,
		}
	}
	return out, nil
}

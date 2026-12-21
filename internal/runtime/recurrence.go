package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	minRepeatDuration = time.Second
	maxRepeatInterval = 30 * 24 * time.Hour
	maxRepeatTimeout  = 24 * time.Hour
)

// RepeatSchedule is an active interval in this runtime's workspace.
// Before the first attempt, LastTriggerID and LastStatus are empty.
type RepeatSchedule struct {
	ResponsibilityID          string
	Every, Timeout            time.Duration
	NextAt                    time.Time
	LastTriggerID, LastStatus string
}

// Repeat enables one interval without starting a run. Repeating identical
// settings keeps the original due time; changing them requires Unrepeat.
func (rt *Runtime) Repeat(ctx context.Context, responsibilityID string, every, timeout time.Duration) (RepeatSchedule, error) {
	if every < minRepeatDuration || every > maxRepeatInterval {
		return RepeatSchedule{}, repeatDurationError("every", maxRepeatInterval)
	}
	if timeout < minRepeatDuration || timeout > maxRepeatTimeout {
		return RepeatSchedule{}, repeatDurationError("timeout", maxRepeatTimeout)
	}
	var saved history.RepeatSchedule
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		saved, err = s.SaveRepeat(ctx, workspace, responsibilityID, every, timeout, rt.clock())
		return err
	})
	return repeatSchedule(saved), err
}

func repeatDurationError(field string, maxDuration time.Duration) error {
	return &inference.InputError{Field: field, Message: fmt.Sprintf("%s must be between %s and %s", field, minRepeatDuration, maxDuration)}
}

// Unrepeat prevents future admission without cancelling already accepted work.
func (rt *Runtime) Unrepeat(ctx context.Context, responsibilityID string) error {
	return rt.withHistory(ctx, func(s *history.Store, workspace string) error {
		return s.DropRepeat(ctx, workspace, responsibilityID)
	})
}

// Repeats lists the active schedules in this runtime's workspace.
func (rt *Runtime) Repeats(ctx context.Context) ([]RepeatSchedule, error) {
	var rows []history.RepeatSchedule
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		rows, err = s.Repeats(ctx, workspace)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]RepeatSchedule, len(rows))
	for i, row := range rows {
		out[i] = repeatSchedule(row)
	}
	return out, nil
}

// RepeatEvent reports payload-free owner progress. A waiting event denotes
// an idle owner; started denotes durable run admission and carries a RunID.
// A completed event carries the same IDs as started. Slots skipped without
// an attempted trigger do not carry a trigger or run ID.
type RepeatEvent struct {
	ResponsibilityID, TriggerID, RunID, Status string
}

// ServeRepeats owns foreground dispatch in this runtime's workspace. It
// polls for edits without holding the workspace writer, consumes due slots
// before dispatch, and never retries one. Each owner runs at most one
// attempt at a time; the ordinary runtime also refuses overlapping runs
// across owners. Cancelling ctx stops the owner and its own active run.
// observe, if non-nil, is called synchronously and must return promptly.
func (rt *Runtime) ServeRepeats(ctx context.Context, observe func(RepeatEvent)) error {
	if observe == nil {
		observe = func(RepeatEvent) {}
	}
	clock := rt.clock()
	started := clock()
	sleep := rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	waiting := false
	var busyFrom, busyThrough time.Time
	for ctx.Err() == nil {
		rows, err := store.Repeats(ctx, workspace)
		if err != nil {
			return err
		}
		delay := time.Second // Also bound observation of changes made by independent clients.
		if len(rows) != 0 {
			delay = min(delay, rows[0].NextAt.Sub(clock()))
		}
		if delay <= 0 {
			waiting = false
			row := rows[0]
			var skip string
			switch {
			case !row.NextAt.After(started):
				skip = "skipped"
			case row.NextAt.After(busyFrom) && !row.NextAt.After(busyThrough):
				skip = "skipped_busy"
			}
			attemptedAt := clock()
			admitted, err := rt.serveRepeat(ctx, store, row, skip, observe)
			if err != nil {
				return err
			}
			if admitted {
				busyFrom, busyThrough = attemptedAt, clock()
			}
			continue
		}
		if !waiting {
			observe(RepeatEvent{Status: "waiting"})
			waiting = true
			continue // Recheck the clock, schedules and cancellation after notifying.
		}
		sleep(ctx, delay)
	}
	return ctx.Err()
}

func (rt *Runtime) serveRepeat(ctx context.Context, store *history.Store, row history.RepeatSchedule, skip string, observe func(RepeatEvent)) (bool, error) {
	id := rand.Text()
	rt.hit("before-repeat-claim")
	status, err := store.AdvanceRepeat(ctx, row, rt.clock(), id, TriggerRequestPrefix+id, skip)
	if err != nil || status == "" {
		return false, err
	}
	ev := RepeatEvent{ResponsibilityID: row.ResponsibilityID, Status: status}
	if status != "pending" {
		observe(ev)
		return false, nil
	}
	ev.TriggerID = id
	rt.hit("after-repeat-claim")
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	run, cancel := context.WithTimeout(ctx, row.Timeout)
	defer cancel()
	work, _, err := rt.trigger(run, row.ResponsibilityID, TriggerOptions{TriggerID: id, Observe: func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" {
			observe(RepeatEvent{ResponsibilityID: row.ResponsibilityID, TriggerID: id, RunID: e.RunID, Status: "started"})
		}
	}}, (*history.Store).BeginRepeatWork, "")
	ev.RunID, ev.Status = work.RunID, work.Outcome
	if ev.RunID == "" {
		ev.Status = unacceptedRepeatStatus(run, err)
		write, done := rt.bounded(ctx)
		defer done()
		if err := store.SettleRepeat(write, row.ResponsibilityID, id, ev.Status); err != nil {
			return false, err
		}
	} else if ev.Status == "" {
		ev.Status = "unfinished"
	}
	observe(ev)
	return ev.RunID != "", nil
}

func unacceptedRepeatStatus(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, ErrWorkspaceBusy):
		return "skipped_busy"
	case ctx.Err() != nil:
		return "cancelled"
	case errors.Is(err, ErrResponsibilityEnded), errors.Is(err, history.ErrRepeatInactive):
		return "refused"
	default:
		return "not_accepted"
	}
}

func repeatSchedule(row history.RepeatSchedule) RepeatSchedule {
	return RepeatSchedule{
		ResponsibilityID: row.ResponsibilityID, Every: row.Every, Timeout: row.Timeout,
		NextAt: row.NextAt, LastTriggerID: row.LastTriggerID, LastStatus: row.LastStatus,
	}
}

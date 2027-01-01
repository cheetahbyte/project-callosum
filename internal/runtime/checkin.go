package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type CheckInOptions struct {
	TriggerOptions
	At          time.Time
	StartWithin time.Duration
	Timeout     time.Duration
	Waiting     func(CheckInWindow)
}

type CheckInWindow struct{ At, Deadline time.Time }

var ErrCheckInMissed = errors.New("assistant check-in missed its start window; nothing was recorded or sent")

func (rt *Runtime) ScheduleCheckIn(ctx context.Context, responsibilityID string, opt CheckInOptions) (AssistantWork, inference.Result, error) {
	switch {
	case !validTriggerID(opt.TriggerID):
		return AssistantWork{}, inference.Result{}, &inference.InputError{Field: "trigger", Message: "a valid explicit trigger ID is required for a check-in"}
	case opt.At.IsZero():
		return AssistantWork{}, inference.Result{}, &inference.InputError{Field: "at", Message: "a check-in due time is required"}
	case opt.StartWithin <= 0:
		return AssistantWork{}, inference.Result{}, &inference.InputError{Field: "start-within", Message: "the check-in start window must be positive"}
	case opt.Timeout <= 0:
		return AssistantWork{}, inference.Result{}, &inference.InputError{Field: "timeout", Message: "the check-in run timeout must be positive"}
	}
	at := opt.At.UTC()
	deadline := at.Add(opt.StartWithin)
	now := rt.clock()
	sleep := rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	waiting := opt.Waiting
	for {
		current := now()
		if err := ctx.Err(); err != nil {
			return AssistantWork{}, inference.Result{}, err
		}
		if !current.Before(deadline) {
			return AssistantWork{}, inference.Result{}, ErrCheckInMissed
		}
		if !current.Before(at) {
			break
		}
		if waiting != nil {
			waiting(CheckInWindow{At: at, Deadline: deadline})
			waiting = nil
			continue
		}
		// Poll wall time so clock corrections do not leave a stale timer armed.
		sleep(ctx, min(at.Sub(current), time.Second))
	}
	run, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()
	return rt.Trigger(run, responsibilityID, opt.TriggerOptions)
}

func sleepCheckIn(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

package runtime

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// AssistantResult identifies an assistant execution with a recorded outcome.
type AssistantResult = history.AssistantResult

// WatchAssistantResults follows this runtime's workspace until ctx ends or
// a read or observer fails. It ignores triggers present at the initial
// snapshot, including pending work, and reports each later trigger once after
// its run has a durable outcome or recovery disposition. It starts no work.
// observe is called synchronously and must return promptly; a nil observer
// discards results. Cancellation stops observation, not the work being watched.
func (rt *Runtime) WatchAssistantResults(ctx context.Context, observe func(AssistantResult) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	baseline, err := store.WorkspaceAssistantWorkIDs(ctx, workspace)
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(baseline))
	for _, id := range baseline {
		seen[id] = struct{}{}
	}

	sleep := rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	for ctx.Err() == nil {
		sleep(ctx, 250*time.Millisecond)
		if err := ctx.Err(); err != nil {
			return err
		}
		results, err := store.WorkspaceAssistantResults(ctx, workspace)
		if err != nil {
			return err
		}
		for _, result := range results {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, ok := seen[result.TriggerID]; ok {
				continue
			}
			seen[result.TriggerID] = struct{}{}
			if observe != nil {
				if err := observe(result); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}

package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// CommitWatchOptions configures each investigation, not the lifetime of the owner.
type CommitWatchOptions struct {
	Timeout time.Duration
	Model   inference.Config
}

// CommitWatchEvent reports the baseline (watching), admission (started), or
// final result or refusal (settled) for the observed HEAD.
type CommitWatchEvent struct {
	Status, Head string
	Work         AssistantWork
	Result       inference.Result
	Err          error
}

// WatchCommits watches the selected checkout in the foreground. It starts
// from the current HEAD, not history, and rebases after its own runs so it
// does not dispatch changes that accumulated while it was working. Canceling
// ctx stops the watcher and any run it owns. The observer is optional, called
// synchronously and must return promptly.
func (rt *Runtime) WatchCommits(ctx context.Context, id string, opt CommitWatchOptions, observe func(CommitWatchEvent)) error {
	if opt.Timeout <= 0 {
		return &inference.InputError{Field: "timeout", Message: "must be positive"}
	}
	if observe == nil {
		observe = func(CommitWatchEvent) {}
	}
	store, dir, err := rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	sleep := rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	if err = store.CheckActiveResponsibility(ctx, dir, id); err != nil {
		return err
	}
	baseline, err := workspace.ReadHEAD(ctx, dir)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	observe(CommitWatchEvent{Status: "watching", Head: baseline})
	for ctx.Err() == nil {
		sleep(ctx, time.Second)
		if ctx.Err() != nil {
			break
		}
		if err := store.CheckActiveResponsibility(ctx, dir, id); err != nil {
			return err
		}
		head, err := workspace.ReadHEAD(ctx, dir)
		if err != nil {
			return err
		}
		if head == baseline {
			continue
		}
		baseline = head
		settled, started := rt.investigateCommit(ctx, id, head, opt, observe)
		if started && ctx.Err() == nil {
			baseline, err = workspace.ReadHEAD(ctx, dir)
		}
		observe(settled)
		if err != nil {
			return err
		}
		if errors.Is(settled.Err, ErrResponsibilityEnded) {
			return settled.Err
		}
	}
	return ctx.Err()
}

func (rt *Runtime) investigateCommit(ctx context.Context, responsibilityID, head string, opt CommitWatchOptions, observe func(CommitWatchEvent)) (CommitWatchEvent, bool) {
	// Fixed-width key for the responsibility and full object ID, independent of the owner or clock.
	id := fmt.Sprintf("commit-%x", sha256.Sum256([]byte(responsibilityID+"\x00"+head)))
	run, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()
	started := false
	work, result, err := rt.trigger(run, responsibilityID, TriggerOptions{
		TriggerID: id, Model: opt.Model, Observe: func(e Event) {
			if e.Kind == EventAccepted && e.ParentRunID == "" {
				started = true
				observe(CommitWatchEvent{Status: "started", Head: head, Work: AssistantWork{
					ID: id, ResponsibilityID: responsibilityID, RunID: e.RunID, ConversationID: e.Accepted.ConversationID,
				}})
			}
		},
	}, (*history.Store).ClaimCommitWork, commitInstruction(head))
	return CommitWatchEvent{Status: "settled", Head: head, Work: work, Result: result, Err: err}, started
}

func commitInstruction(head string) string {
	return fmt.Sprintf(`Investigate the exact observed Git commit (revision data): %q.
Use this revision, not the current HEAD, as the subject of the investigation.
Do not change the checkout's HEAD, create commits, or publish anything.
Return a concise decision with four nonempty lines:
Finding: ...
Evidence: ...
Recommendation: ...
Alternative: ...
If there is no action to consider, say so plainly.`, head)
}

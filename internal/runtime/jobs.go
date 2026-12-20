package runtime

import (
	"context"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// JobBusyError is ErrWorkspaceBusy for a workspace held by the background
// job JobID (see package jobs) rather than by an agent run. Nothing was
// recorded or sent. The job's owner or any other client can stop it; the
// refused request is not queued and may be sent again once the job settled.
type JobBusyError struct{ JobID string }

func (e *JobBusyError) Error() string {
	return fmt.Sprintf("background job %s is using this workspace", e.JobID)
}

// Unwrap returns ErrWorkspaceBusy.
func (e *JobBusyError) Unwrap() error { return ErrWorkspaceBusy }

// jobBusy names the living job that holds workspace, if one does; else it
// returns ErrWorkspaceBusy. It only reads the store.
func jobBusy(ctx context.Context, store *history.Store, workspace string) error {
	recs, err := store.Jobs(ctx, workspace)
	if err != nil {
		return ErrWorkspaceBusy // the refusal stands; only its detail is lost
	}
	for _, rec := range recs {
		if !rec.Settled() && rec.Live {
			return &JobBusyError{JobID: rec.ID}
		}
	}
	return ErrWorkspaceBusy
}

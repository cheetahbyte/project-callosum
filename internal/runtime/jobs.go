package runtime

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
)

func OpenJobs(ctx context.Context, dataDir string) (*jobs.Manager, error) {
	switch {
	case dataDir == "":
		return nil, ErrNoDataDir
	case !filepath.IsAbs(dataDir):
		return nil, ErrDataDirRelative
	}
	return jobs.Open(ctx, dataDir)
}

func (rt *Runtime) OpenJobManager(ctx context.Context) (*jobs.Manager, error) {
	return OpenJobs(ctx, rt.opt.DataDir)
}

type JobBusyError struct{ JobID string }

func (e *JobBusyError) Error() string {
	return fmt.Sprintf("background job %s is using this workspace", e.JobID)
}

func (e *JobBusyError) Unwrap() error { return ErrWorkspaceBusy }

func jobBusy(ctx context.Context, store *history.Store, workspace string) error {
	recs, err := store.Jobs(ctx, workspace)
	if err != nil {
		return ErrWorkspaceBusy
	}
	for _, rec := range recs {
		if !rec.Settled() && rec.Live && rec.RunID == "" {
			return &JobBusyError{JobID: rec.ID}
		}
	}
	return ErrWorkspaceBusy
}

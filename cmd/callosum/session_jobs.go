package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// Jobs opens the runtime's job manager for the interactive session. The
// session hosts it in this process; the manager decides everything about
// the jobs, and no process is started for it.
func (p *inProcess) Jobs(ctx context.Context) (*jobs.Manager, error) {
	m, err := runtime.OpenJobs(ctx, p.dataDir)
	if err != nil {
		return nil, errors.New(errText(err))
	}
	return m, nil
}

// jobBusy explains a turn refused because a background job holds the
// workspace. The session gives the prompt back unsent.
func jobBusy(e *runtime.JobBusyError) error {
	id := e.JobID[:min(8, len(e.JobID))]
	return fmt.Errorf("%w: job %s is running in this workspace, which takes one job or coding turn at a time; /job stop %s stops it, /cd PATH works in another checkout meanwhile",
		terminal.ErrUnsendable, id, id)
}

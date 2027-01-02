package runtime

import (
	"context"
	"path/filepath"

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

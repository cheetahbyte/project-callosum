package runtime

import (
	"context"
	goruntime "runtime"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const branchWait = 2 * time.Second

func (rt *Runtime) environment(ctx context.Context) *inference.Environment {
	workspace, err := rt.canonicalWorkspace()
	if err != nil {
		return &inference.Environment{}
	}
	ctx, cancel := context.WithTimeout(ctx, branchWait)
	defer cancel()
	branch, _ := overviewGit(ctx, workspace, "symbolic-ref", "--quiet", "--short", "HEAD")
	return &inference.Environment{Workspace: workspace, Platform: goruntime.GOOS, Branch: branch}
}

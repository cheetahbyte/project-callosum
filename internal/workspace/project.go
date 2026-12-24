package workspace

import (
	"context"
	"path/filepath"
)

// ProjectName names the project a checkout belongs to: the directory of the
// main checkout of its repository, or dir itself outside Git.
func ProjectName(ctx context.Context, dir string) string {
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil && filepath.Base(common) == ".git" {
		return filepath.Base(filepath.Dir(common))
	}
	return filepath.Base(dir)
}

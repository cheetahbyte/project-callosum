package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// CheckoutFamily lists the canonical working-tree roots in dir's local Git
// family. Without Git discovery it stays in dir. Stale registrations are
// not enough to authorize reading another workspace's history.
func CheckoutFamily(ctx context.Context, dir string) ([]string, error) {
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return []string{dir}, ctx.Err()
	}
	identity, err := os.Stat(common)
	if err != nil {
		return nil, err
	}
	list, err := worktrees(ctx, dir)
	if err != nil {
		return nil, err
	}
	var roots []string
	seen := make(map[string]bool, len(list))
	for _, path := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, err := filepath.EvalSymlinks(path)
		if err != nil || seen[root] {
			continue
		}
		if checkoutOf(ctx, root, identity) {
			roots = append(roots, root)
			seen[root] = true
		}
	}
	return roots, ctx.Err()
}

func checkoutOf(ctx context.Context, root string, family os.FileInfo) bool {
	out, err := git(ctx, root, "rev-parse", "--show-prefix", "--is-inside-work-tree", "--path-format=absolute", "--git-common-dir")
	// The prefix must be empty (at the root) and the checkout must not be bare.
	common, ok := strings.CutPrefix(out, "\ntrue\n")
	if err != nil || !ok {
		return false
	}
	info, err := os.Stat(common)
	return err == nil && os.SameFile(info, family)
}

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CheckoutFamily lists the canonical working-tree roots in dir's local Git
// family. Without Git discovery it stays in dir. Stale registrations are
// not enough to authorize reading another workspace's history.
func CheckoutFamily(ctx context.Context, dir string) ([]string, error) {
	return CheckoutFamilyMatching(ctx, dir, nil)
}

// CheckoutFamilyMatching is like CheckoutFamily, except that when match is
// non-nil it only validates and returns candidate roots for which match(root)
// reports true. Skipping candidates that hold no history avoids spawning a Git
// probe per unused worktree while still authorizing every returned root.
func CheckoutFamilyMatching(ctx context.Context, dir string, match func(root string) bool) ([]string, error) {
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		if match != nil && !match(dir) {
			return nil, ctx.Err()
		}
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
	// Keep validating each checkout's current Git identity, but overlap
	// independent Git subprocesses without launching one per worktree at once.
	const maxProbes = 8
	var probes sync.WaitGroup
	slots := make(chan struct{}, maxProbes)
	checked := make([]string, len(list))
	for i, path := range list {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		probes.Go(func() {
			defer func() { <-slots }()
			root, err := filepath.EvalSymlinks(path)
			if err != nil || (match != nil && !match(root)) {
				return
			}
			if checkoutOf(ctx, root, identity) {
				checked[i] = root
			}
		})
	}
	probes.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var roots []string
	seen := make(map[string]bool, len(list))
	for _, root := range checked {
		if root != "" && !seen[root] {
			roots = append(roots, root)
			seen[root] = true
		}
	}
	return roots, nil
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

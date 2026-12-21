package workspace

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ReadHEAD returns the full commit object ID of the checkout containing dir.
// It resolves only local objects and does not consult ambient Git overrides.
func ReadHEAD(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "--no-pager", "--no-replace-objects", "rev-parse", "--is-inside-work-tree", "--verify", "HEAD^{commit}")
	cmd.Dir = dir
	cmd.Env = append(gitEnvironment(), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("read checkout HEAD (a local commit is required): %w", err)
	}
	head, ok := strings.CutPrefix(strings.TrimSuffix(string(out), "\n"), "true\n")
	if !ok || (len(head) != 40 && len(head) != 64) || strings.ToLower(head) != head {
		return "", errors.New("checkout HEAD is not a full Git commit ID")
	}
	if _, err := hex.DecodeString(head); err != nil {
		return "", errors.New("checkout HEAD is not a full Git commit ID")
	}
	return head, nil
}

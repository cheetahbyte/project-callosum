package check

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Tree is a working tree fingerprint. Print is empty and Git false outside
// a git repository.
type Tree struct {
	Repo  string
	Print string
	Git   bool
}

// Fingerprint computes a fingerprint of the Git working tree containing dir.
func Fingerprint(ctx context.Context, dir string) Tree {
	// Run independent Git reads together. All three cover the whole tree
	// even when a tool has changed the working directory to a subdirectory.
	var wg sync.WaitGroup
	var others []byte
	var listErr, diffErr error
	h := sha256.New()
	wg.Go(func() {
		others, listErr = gitOutput(ctx, dir, "ls-files", "-z", "--others", "--exclude-standard", "--full-name", "--", ":/")
	})
	wg.Go(func() {
		diffErr = gitTo(ctx, dir, h, "diff", "HEAD", "--no-relative", "--no-ext-diff", "--binary", "--")
	})
	out, err := gitOutput(ctx, dir, "rev-parse", "--show-toplevel", "--verify", "HEAD")
	wg.Wait()
	if listErr != nil {
		return Tree{}
	}
	// Split from the end: the repository path may contain newlines.
	root := bytes.TrimSuffix(out, []byte{'\n'})
	if err == nil {
		i := bytes.LastIndexByte(root, '\n')
		if i < 1 || diffErr != nil {
			return Tree{}
		}
		_, _ = fmt.Fprintf(h, "\x00head %s\n", root[i+1:])
		root = root[:i]
	} else {
		// Do not rely on partial output from failed HEAD verification.
		top, ok := repoTop(ctx, dir)
		if !ok {
			return Tree{}
		}
		root = []byte(top)
		h.Reset()
		_, _ = io.WriteString(h, "head none\n")
		if gitTo(ctx, dir, h, "diff", "--cached", "--no-relative", "--no-ext-diff", "--binary") != nil ||
			gitTo(ctx, dir, h, "diff", "--no-relative", "--no-ext-diff", "--binary") != nil {
			return Tree{}
		}
	}
	top := canonicalRoot(string(root))
	_, _ = io.WriteString(h, "\x00untracked\n")
	for _, rel := range splitZ(others) {
		if info, err := os.Lstat(filepath.Join(top, rel)); err == nil {
			_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\n", rel, info.Size(), info.ModTime().UnixNano())
		} else {
			_, _ = fmt.Fprintf(h, "%s\x00missing\n", rel)
		}
	}
	return Tree{Repo: top, Print: hex.EncodeToString(h.Sum(nil)), Git: true}
}

func repoTop(ctx context.Context, dir string) (string, bool) {
	out, err := gitOutput(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return "", false
	}
	return canonicalRoot(top), true
}

func canonicalRoot(top string) string {
	if resolved, err := filepath.EvalSymlinks(top); err == nil {
		top = resolved
	}
	return top
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) // #nosec G204 -- invokes git with internal subcommand arguments
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd
}

func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return gitCommand(ctx, dir, args...).Output()
}

func gitTo(ctx context.Context, dir string, w io.Writer, args ...string) error {
	cmd := gitCommand(ctx, dir, args...)
	cmd.Stdout = w
	return cmd.Run()
}

func splitZ(out []byte) []string {
	var list []string
	for _, s := range strings.Split(string(out), "\x00") {
		if s != "" {
			list = append(list, s)
		}
	}
	return list
}

//go:build darwin || linux

package hosted_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestHostStartsCleanupWithoutAClient(t *testing.T) {
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.answer("unexpected") })
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // Fixed commands in disposable checkouts.
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_COMMITTER_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_EMAIL=test@example.org")
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, data)
		}
	}
	git(e.workspace, "init", "-q", "-b", "main")
	git(e.workspace, "commit", "-qm", "base", "--allow-empty")
	rt := e.runtime(runtime.Seams{})
	work, err := rt.CreateNamedWorkspace(t.Context(), "HEAD", "feature")
	if err != nil {
		t.Fatal(err)
	}
	file := "finished.txt"
	if err = os.WriteFile(filepath.Join(work.Path, file), []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	git(work.Path, "add", file)
	git(work.Path, "commit", "-qm", "feature")
	git(e.workspace, "merge", "--ff-only", "feature")
	if _, err = rt.SetWorkspaceCleanup(t.Context(), runtime.WorkspaceCleanupPolicy{Enabled: true, Target: "main"}); err != nil {
		t.Fatal(err)
	}
	e.serve(e.runtime(runtime.Seams{}))
	ctx := testCtx(t)
	for {
		view, readErr := rt.ReadWorkspaceCleanup(ctx)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, w := range view.Checkouts {
			if w.Path == work.Path && w.RetireAt != nil {
				if left := time.Until(*w.RetireAt); left < 23*time.Hour || left > 24*time.Hour {
					t.Fatalf("unexpected deadline: %v", left)
				}
				e.wantModelRequests(0)
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("host did not start grace period: %+v", view)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

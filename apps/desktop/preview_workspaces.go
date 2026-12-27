//go:build preview

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func previewGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // Fixed demo commands in the temporary project only.
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_AUTHOR_NAME=Demo", "GIT_COMMITTER_NAME=Demo", "GIT_AUTHOR_EMAIL=demo@example.org", "GIT_COMMITTER_EMAIL=demo@example.org"}
	if data, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, data)
	}
	return nil
}

func previewMerge(ctx context.Context, rt *runtime.Runtime, project, branch, file string) (string, error) {
	w, err := rt.CreateNamedWorkspace(ctx, "HEAD", branch)
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(w.Path, file), []byte(branch+"\n"), 0600); err != nil {
		return "", err
	}
	if err = previewGit(ctx, w.Path, "add", file); err != nil {
		return "", err
	}
	if err = previewGit(ctx, w.Path, "commit", "-qm", branch); err != nil {
		return "", err
	}
	return w.Path, previewGit(ctx, project, "merge", "--ff-only", branch)
}

func seedWorkspaces(ctx context.Context, b *backend, project string) error {
	if err := previewGit(ctx, project, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := previewGit(ctx, project, "commit", "--allow-empty", "-qm", "Voice Notes"); err != nil {
		return err
	}
	rt := b.runtime(project)
	if _, err := rt.CreateProject(ctx, "Voice Notes"); err != nil {
		return err
	}
	if _, err := rt.SetWorkspaceCleanup(ctx, runtime.WorkspaceCleanupPolicy{Enabled: true, Target: "main"}); err != nil {
		return err
	}
	if _, err := previewMerge(ctx, rt, project, "fix/waveform", "waveform.md"); err != nil {
		return err
	}
	yesterday := runtime.New(runtime.Options{DataDir: b.dataDir, Workspace: project, Seams: runtime.Seams{Now: func() time.Time { return time.Now().Add(-25 * time.Hour) }}})
	if _, err := yesterday.SweepWorkspaces(ctx); err != nil {
		return err
	}
	sweep, err := rt.SweepWorkspaces(ctx)
	if err != nil {
		return err
	}
	if len(sweep.Retirements) != 1 {
		return fmt.Errorf("expected a recoverable demo checkout: %+v", sweep)
	}
	keys, err := previewMerge(ctx, rt, project, "feat/shortcuts", "shortcuts.md")
	if err != nil {
		return err
	}
	draft, err := rt.CreateNamedWorkspace(ctx, "HEAD", "feat/export")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(draft.Path, "export.md"), []byte("Compare Markdown and plain text."), 0600); err != nil {
		return err
	}
	for _, sample := range []struct{ path, prompt string }{{project, previewPlan}, {keys, "Add keyboard shortcuts for recording"}, {draft.Path, "Review the offline export draft"}} {
		if _, err = b.runtime(sample.path).Run(ctx, runtime.Request{Prompt: sample.prompt, Name: sample.prompt}, nil); err != nil {
			return err
		}
	}
	_, err = rt.SweepWorkspaces(ctx)
	return err
}

func startWorkspaceBenchmark(ctx context.Context, b *backend, project string) error {
	c, _, err := b.host(ctx, project, "")
	if err != nil {
		return err
	}
	defer c.CloseIdleConnections()
	_, err = c.Start(ctx, wire.StartRequest{RequestID: "demo-benchmark", Worktree: true, Branch: "perf/dictation", Prompt: previewRun, Name: "Benchmark 100 voice notes"})
	return err
}

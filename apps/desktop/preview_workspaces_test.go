//go:build preview

package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestWorkspaceDemoRecovery(t *testing.T) {
	root, err := os.MkdirTemp("../..", ".demo-") //nolint:usetesting // Match the preview's short socket path on macOS.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "Voice Notes")
	if err = os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	server := httptest.NewServer(previewModel(done))
	t.Cleanup(server.Close)
	env := map[string]string{"SOMA_URL": server.URL, "SOMA_TOKEN": "preview", "SOMA_UPSTREAM": "local", "SOMA_MODEL": "Demo"}
	f := &fixture{t: t, home: dir, project: project, config: filepath.Join(dir, "preview.json"), back: &backend{home: dir, dataDir: dir, environment: func(k string) string { return env[k] }}}
	ctx := t.Context()
	if err = seedWorkspaces(ctx, f.back, project); err != nil {
		t.Fatal(err)
	}
	f.serve(project)
	t.Cleanup(func() { close(done) })
	if err = startWorkspaceBenchmark(ctx, f.back, project); err != nil {
		t.Fatal(err)
	}
	rt := f.back.runtime(project)
	read := func() runtime.WorkspaceCleanupView {
		t.Helper()
		v, e := rt.ReadWorkspaceCleanup(ctx)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	lookup := func(name string) runtime.WorkspaceCleanupItem {
		t.Helper()
		for _, item := range read().Checkouts {
			if item.Branch == name {
				return item
			}
		}
		t.Fatalf("missing %s", name)
		return runtime.WorkspaceCleanupItem{}
	}
	if lookup("perf/dictation").Activity != "in_use" || lookup("feat/export").Eligible {
		t.Fatal("expected active and dirty workspaces to stay protected")
	}
	item := lookup("feat/shortcuts")
	if item.RetireAt == nil {
		t.Fatal("missing cleanup countdown")
	}
	if err = rt.KeepWorkspace(ctx, item.Path); err != nil {
		t.Fatal(err)
	}
	if kept := lookup(item.Branch); !kept.Kept || kept.RetireAt != nil {
		t.Fatal("keep did not cancel retirement")
	}
	if err = rt.ReleaseWorkspace(ctx, item.Path); err != nil {
		t.Fatal(err)
	}
	if lookup(item.Branch).Kept {
		t.Fatal("release failed")
	}
	r := read().Retirements[0]
	if err = rt.RestoreWorkspace(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(r.Path, "waveform.md"))
	if err != nil || string(data) != "fix/waveform\n" || !lookup(r.Branch).Kept {
		t.Fatalf("restored content %q: %v", data, err)
	}
}

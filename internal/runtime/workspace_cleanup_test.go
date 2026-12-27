package runtime_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func cleanupItem(t *testing.T, rt *runtime.Runtime, path string) runtime.WorkspaceCleanupItem {
	t.Helper()
	view, err := rt.ReadWorkspaceCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(view.Checkouts, func(c runtime.WorkspaceCleanupItem) bool { return c.Path == path })
	if i < 0 {
		t.Fatalf("no checkout %s in %+v", path, view)
	}
	return view.Checkouts[i]
}

func cleanupBlocked(blockers []runtime.WorkspaceCleanupBlocker, code string) bool {
	return slices.ContainsFunc(blockers, func(b runtime.WorkspaceCleanupBlocker) bool { return b.Code == code && b.Detail != "" })
}

func TestReadWorkspaceCleanupShowsMergedWorkWithoutOfferingToRemoveIt(t *testing.T) {
	rt, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	created, err := rt.CreateWorkspace(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, created.Path, "switch", "-q", "-c", "feature")
	fixtureGit(t, created.Path, "commit", "-q", "--allow-empty", "-m", "work")
	fixtureGit(t, source, "merge", "-q", "--no-ff", "-m", "merge", "feature")
	gateway := done(t)
	_, accepted := lifeComplete(t, reopen(data, created.Path), runtime.Request{Prompt: "Build the feature", Model: gateway.model()})
	requests := len(gateway.requests())
	state := func() string {
		return fixtureGit(t, source, "for-each-ref") + fixtureGit(t, source, "worktree", "list", "--porcelain")
	}
	before := state()

	reloaded := reopen(data, source)
	view, err := reloaded.ReadWorkspaceCleanup(t.Context())
	if err != nil || view.Version != runtime.ReadVersion || view.Target.Branch != "main" || len(view.Checkouts) != 2 {
		t.Fatalf("view = %+v, %v", view, err)
	}
	if view.Policy.Enabled || len(view.Blockers) != 1 || !cleanupBlocked(view.Blockers, "policy_off") {
		t.Errorf("policy = %+v, blockers = %+v, want cleanup off", view.Policy, view.Blockers)
	}
	got := cleanupItem(t, reloaded, created.Path)
	if got.Merge.State != "merged" || got.Merge.Evidence != "ancestry" || got.Activity != "idle" || got.Ownership != "unknown" || got.Eligible {
		t.Errorf("checkout = %+v", got)
	}
	if len(got.Blockers) != 1 || !cleanupBlocked(got.Blockers, "ownership_unknown") {
		t.Errorf("blockers = %+v, want only unknown ownership", got.Blockers)
	}
	if len(got.Threads) != 1 || got.Threads[0].ID != accepted.ConversationID || got.Threads[0].Title != "Build the feature" {
		t.Errorf("threads = %+v", got.Threads)
	}
	if after := state(); after != before || len(gateway.requests()) != requests {
		t.Errorf("the preview changed Git or contacted the model:\n%s\nwant:\n%s", after, before)
	}
	if b, err := json.Marshal(view); err != nil || strings.Contains(string(b), "null") {
		t.Errorf("view does not encode: %s, %v", b, err)
	}
}

func TestReadWorkspaceCleanupShowsALiveRunAsInUse(t *testing.T) {
	rt, source, _ := host(t, runtime.Seams{})
	commitFixture(t, source)
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	if got := cleanupItem(t, rt, source); got.Activity != "in_use" || !cleanupBlocked(got.Blockers, "in_use") {
		t.Errorf("during the run: %+v", got)
	}
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
	if got := cleanupItem(t, rt, source); got.Activity != "idle" || cleanupBlocked(got.Blockers, "in_use") {
		t.Errorf("after the run: %+v", got)
	}
}

func TestReadWorkspaceCleanupShowsABackgroundJobAsInUse(t *testing.T) {
	rt, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	gate := filepath.Join(t.TempDir(), "gate")
	h, err := jobManager(t, data).Start(t.Context(), jobs.Request{Workspace: source, Command: []string{os.Args[0], "job-fixture", gate}})
	if err != nil {
		t.Fatal(err)
	}
	if got := cleanupItem(t, rt, source); got.Activity != "in_use" {
		t.Errorf("during the job: %+v", got)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-h.Done()
	if got := cleanupItem(t, rt, source); got.Activity != "idle" {
		t.Errorf("after the job: %+v", got)
	}
}

func TestReadWorkspaceCleanupNeedsARepository(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	if view, err := rt.ReadWorkspaceCleanup(t.Context()); err == nil {
		t.Fatalf("view outside a repository = %+v", view)
	}
}

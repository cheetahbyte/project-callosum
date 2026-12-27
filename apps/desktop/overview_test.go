package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (f *fixture) worktree(branch string) string {
	f.t.Helper()
	parent, err := filepath.EvalSymlinks(f.t.TempDir())
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(parent, branch)
	f.git("worktree", "add", "-q", "-b", branch, "--", path, "HEAD")
	f.serve(path)
	return path
}

func (w *window) finished() string {
	w.t.Helper()
	w.until("the end of the run", func() bool {
		c := w.app.current.Peek()
		return c.id.Peek() != "" && c.live.Peek() == nil && len(c.turns.Peek()) > 0
	})
	return w.app.current.Peek().id.Peek()
}

func (w *window) overview(project string) {
	w.t.Helper()
	w.click("Project " + filepath.Base(project))
	w.until("the overview", func() bool {
		p := w.app.current.Peek().page
		return p != nil && p.known.Peek() && !p.loading.Peek()
	})
}

func TestOverviewStartsAndReopensSessionsInTheChosenCheckout(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("feature")
	w := f.open()
	w.overview(f.project)
	w.click("Workspace " + linked)
	w.shows("No sessions")
	w.click("New session in " + linked)
	w.shows("feature · feature")
	if chats, err := f.back.runtime(linked).ReadConversations(t.Context()); err != nil || len(chats.Conversations) != 0 || len(f.soma.Turns()) != 0 {
		t.Fatalf("choosing started work: %+v, %v", chats, err)
	}
	w.send("Work in feature")
	inFeature := w.finished()
	w.overview(f.project)
	w.click("New session in " + f.project)
	w.send("Work in main")
	inMain := w.finished()
	turns := len(f.soma.Turns())

	again := f.open()
	for range 2 {
		for _, want := range []struct{ title, id, path, branch string }{
			{"Work in feature", inFeature, linked, "feature"}, {"Work in main", inMain, f.project, "main"},
		} {
			again.overview(f.project)
			again.shows(want.title)
			again.click("Session " + want.title)
			again.shows("Hello ada.")
			c := again.app.current.Peek()
			if at := c.place.checkout.Peek(); c.id.Peek() != want.id || c.workspace != want.path || at.Path != want.path || at.Branch != want.branch {
				t.Errorf("opened %s in %s: %+v; want %+v", c.id.Peek(), c.workspace, at, want)
			}
			view, err := f.back.conversation(t.Context(), want.path, want.id)
			if err != nil || len(view.Turns) != 1 || view.Turns[0].Prompt != want.title {
				t.Errorf("saved in %s: %+v, %v", want.path, view, err)
			}
		}
	}
	again.overview(f.project)
	again.snapshot("overview")
	if n := len(f.soma.Turns()); n != turns {
		t.Errorf("opening sent %d requests", n-turns)
	}
	if list, err := f.back.assistants(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("assistants: %+v, %v", list, err)
	}
}

func TestReplacedCheckoutKeepsItsSessionAndRefusesWork(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("feature")
	w := f.open()
	w.overview(f.project)
	w.click("New session in " + linked)
	w.send("Work in feature")
	w.finished()
	w.overview(f.project)
	w.click("New session in " + linked)
	w.until("the checked workspace", func() bool { return w.app.current.Peek().id.Peek() == "" && w.HasText("feature · feature") })
	turns := len(f.soma.Turns())

	if err := os.Rename(linked, linked+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	w.send("Do not run here")
	w.until("the refusal", func() bool { return strings.Contains(w.app.current.Peek().problem.Peek(), "Nothing was sent") })
	if got := w.app.current.Peek().draft.Peek(); got != "Do not run here" {
		t.Errorf("draft %q", got)
	}
	w.overview(f.project)
	w.shows("feature · unavailable")
	if err := w.Click("New session in " + linked); err == nil {
		t.Error("a new session is offered in the replaced checkout")
	}
	w.click("Session Work in feature")
	w.shows("Hello ada.")
	w.send("Continue")
	w.until("the refused reply", func() bool { return strings.Contains(w.app.current.Peek().problem.Peek(), "Nothing was sent") })
	if n := len(f.soma.Turns()); n != turns {
		t.Errorf("%d requests ran in the replaced checkout", n-turns)
	}
}

func TestOverviewDropsAReadOfAnEarlierChoice(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("feature")
	w := f.open()
	w.send("Work in main")
	w.finished()
	w.overview(f.project)
	p := w.app.current.Peek().page
	for range 10 {
		w.app.showWorkspace(p, f.project)
		w.app.showWorkspace(p, linked)
	}
	settled := time.Now().Add(time.Second)
	w.until("the late reads", func() bool {
		if n := len(p.sessions.Peek()); n != 0 {
			t.Fatalf("%d sessions of another workspace are shown", n)
		}
		return !p.loading.Peek() && time.Now().After(settled)
	})
	if p.only.Peek() != linked || p.problem.Peek() != "" {
		t.Errorf("shown workspace %s: %s", p.only.Peek(), p.problem.Peek())
	}
}

func TestOverviewInspectsCleanupWithoutStartingWork(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("topic")
	w := f.open()
	w.overview(f.project)
	w.shows("topic · Not managed by Callosum")
	if w.HasText("Actions for topic") {
		t.Error("cleanup actions are offered for an unmanaged checkout")
	}
	w.click("Cleanup settings")
	w.shows("Automatic cleanup is off")
	w.click("Cleanup settings")
	w.until("closed settings", func() bool { return !w.HasText("Automatic cleanup is off") })
	w.click("Workspace " + linked)
	w.shows("No sessions")
	if len(f.soma.Turns()) != 0 {
		t.Fatal("inspecting cleanup started work")
	}
}

func TestOverviewCleanupPolicyAndKeep(t *testing.T) {
	f := newFixture(t)
	rt := f.back.runtime(f.project)
	work, err := rt.CreateNamedWorkspace(t.Context(), "HEAD", "managed")
	if err != nil {
		t.Fatal(err)
	}
	w := f.open()
	w.overview(f.project)
	page := w.app.current.Peek().page
	settled := func() {
		w.until("settled statuses", func() bool { return !page.cleanup.Peek().loading && !page.loading.Peek() })
	}
	w.click("Cleanup settings")
	w.shows("Automatic cleanup is off")
	w.click("Set up cleanup")
	w.shows("Keep all local branches. No GitHub requests.")
	if view, readErr := rt.ReadWorkspaceCleanup(t.Context()); readErr != nil || view.Policy.Enabled {
		t.Fatalf("opening the setup changed the policy: %+v, %v", view.Policy, readErr)
	}
	w.click("Enable for main")
	w.shows("Cleanup into main · 24 hours grace")
	settled()
	w.click("Cleanup settings")
	w.click("Actions for managed")
	w.shows("Exclude from automatic cleanup")
	if page.only.Peek() != "" || w.HasText("Excluded from cleanup") {
		t.Error("opening the actions changed something")
	}
	w.click("Exclude from automatic cleanup")
	w.shows("managed · Excluded from cleanup")
	settled()
	if page.only.Peek() != "" {
		t.Error("the action also chose the workspace")
	}
	view, err := rt.ReadWorkspaceCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !view.Policy.Enabled || view.Policy.DeleteBranch || view.Policy.GitHub {
		t.Fatalf("unexpected policy %+v", view.Policy)
	}
	kept := false
	for _, item := range view.Checkouts {
		if item.Path == work.Path {
			kept = item.Kept
		}
	}
	if !kept {
		t.Error("managed checkout not kept")
	}
	w.click("Actions for managed")
	w.click("Allow automatic cleanup")
	w.until("cleanup allowed", func() bool { return !w.HasText("managed · Excluded from cleanup") })
	settled()
	w.click("Cleanup settings")
	w.click("Turn off automatic cleanup")
	w.shows("Automatic cleanup is off")
	view, err = rt.ReadWorkspaceCleanup(t.Context())
	if err != nil || view.Policy.Enabled || slices.ContainsFunc(view.Checkouts, func(x runtime.WorkspaceCleanupItem) bool { return x.Kept }) {
		t.Errorf("after allowing and turning off: %+v, %v", view, err)
	}
}

func TestOverviewShowsAFailedStatusCheckUntilItSucceeds(t *testing.T) {
	f := newFixture(t)
	f.worktree("topic")
	w := f.open()
	w.overview(f.project)
	w.shows("topic · Not managed by Callosum")
	head := filepath.Join(f.project, ".git", "HEAD")
	if err := os.Rename(head, head+".away"); err != nil {
		t.Fatal(err)
	}
	w.click("Cleanup settings")
	w.click("Refresh statuses")
	w.shows("Could not check workspace statuses: ")
	if err := os.Rename(head+".away", head); err != nil {
		t.Fatal(err)
	}
	page := w.app.current.Peek().page
	w.until("the failed check", func() bool { return !page.cleanup.Peek().loading && !page.loading.Peek() })
	w.click("Refresh statuses")
	w.until("the statuses", func() bool {
		return w.HasText("topic · Not managed by Callosum") && !w.HasText("Could not check workspace statuses")
	})
}

func TestOverviewOfAPlainFolderHasNoCleanup(t *testing.T) {
	f := newFixture(t)
	if err := os.RemoveAll(filepath.Join(f.project, ".git")); err != nil {
		t.Fatal(err)
	}
	w := f.open()
	w.overview(f.project)
	if w.HasText("Cleanup settings") || w.HasText("Could not check") || !w.HasText("New session in "+f.project) {
		t.Errorf("shown: %q", w.Texts())
	}
}

func TestArchiveWordsKeepsPaths(t *testing.T) {
	got := archiveWords("only a retired workspace at /data/retired/abc changed during its retirement")
	if want := "only an archived workspace at /data/retired/abc changed during its archiving"; got != want {
		t.Errorf("got %q", got)
	}
}

func (f *fixture) merged(branch string) string {
	f.t.Helper()
	work, err := f.back.runtime(f.project).CreateNamedWorkspace(f.t.Context(), "HEAD", branch)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work.Path, "work.txt"), []byte(branch+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.git("-C", work.Path, "add", ".")
	f.git("-C", work.Path, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", branch)
	f.git("merge", "-q", "--ff-only", branch)
	return work.Path
}

func (f *fixture) sweep(at time.Time) []runtime.WorkspaceRetirement {
	f.t.Helper()
	view, err := runtime.New(runtime.Options{DataDir: f.home, Workspace: f.project, Seams: runtime.Seams{Now: func() time.Time { return at }}}).SweepWorkspaces(f.t.Context())
	if err != nil || len(view.Failures) != 0 {
		f.t.Fatalf("sweep: %+v, %v", view, err)
	}
	return view.Retirements
}

func TestOverviewRestoresARetiredWorkspace(t *testing.T) {
	f := newFixture(t)
	rt := f.back.runtime(f.project)
	if _, err := rt.SetWorkspaceCleanup(t.Context(), runtime.WorkspaceCleanupPolicy{Enabled: true, Target: "main"}); err != nil {
		t.Fatal(err)
	}
	path := f.merged("fix/waveform")
	if _, err := f.back.runtime(path).Run(t.Context(), runtime.Request{Prompt: "Draw the waveform", Name: "Draw the waveform"}, nil); err != nil {
		t.Fatal(err)
	}
	f.sweep(time.Now().Add(-25 * time.Hour))
	if retired := f.sweep(time.Now()); len(retired) != 1 || retired[0].State != "retired" {
		t.Fatalf("retired %+v", retired)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the retired checkout is still at its path: %v", err)
	}

	w := f.open()
	w.overview(f.project)
	w.shows("Archived workspaces (1)")
	if w.HasText("unavailable") || w.HasText("Unavailable") {
		t.Error("an archived workspace is shown as unavailable")
	}
	if w.HasText("Restore workspace") || w.HasText("Workspace "+path) {
		t.Error("the archived workspaces are not collapsed")
	}
	w.click("Archived workspaces (1)")
	w.click("Workspace " + path)
	w.shows(filepath.Join(f.home, "retired"))
	w.click("Show all sessions")
	w.shows("Restore workspace fix/waveform")
	if err := w.Click("New session in " + path); err == nil {
		t.Error("a new session is offered in the retired checkout")
	}
	w.shows("Session Draw the waveform")
	w.click("Session Draw the waveform")
	w.shows("Hello ada.")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	w.overview(f.project)
	w.click("Restore workspace fix/waveform")
	page := w.app.current.Peek().page
	w.shows("Could not restore fix/waveform: ")
	if err := w.Click("New session in " + path); err == nil {
		t.Error("a new session is offered at the occupied path of the retired checkout")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w.until("the read after the refusal", func() bool { return !page.loading.Peek() })
	if !w.HasText("Could not restore fix/waveform: ") || !w.HasText("Restore workspace fix/waveform") {
		t.Error("the refusal or the recovery is gone after a reload")
	}
	w.click("Restore workspace fix/waveform")
	w.shows("fix/waveform · Excluded from cleanup")
	w.until("a usable checkout", func() bool { return w.HasText("New session in " + path) })
	if data, err := os.ReadFile(filepath.Join(path, "work.txt")); err != nil || string(data) != "fix/waveform\n" { //nolint:gosec // The checkout of this test.
		t.Errorf("restored %q, %v", data, err)
	}
	if w.HasText("Restore workspace") || w.HasText("Archived workspaces") || page.cleanup.Peek().problem != "" {
		t.Error("the restored checkout can be restored again")
	}
}

func TestOverviewTellsAMissingWorkspaceFromAnActiveOne(t *testing.T) {
	f := newFixture(t)
	gone, busy := f.worktree("gone"), f.worktree("busy")
	w := f.open()
	w.overview(f.project)
	w.click("New session in " + busy)
	release := f.hold()
	w.send("Keep going")
	w.until("the run", func() bool { return w.app.current.Peek().id.Peek() != "" })
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	w.overview(f.project)
	w.shows("Unavailable: the folder is missing")
	if w.HasText("Restore workspace") || w.HasText("Archived") {
		t.Error("a missing workspace is offered for recovery")
	}
	w.shows("busy · " + workingStatus)
	w.click("Workspace " + gone)
	w.shows("No sessions")
	w.shows("Sessions in gone")
	if !w.HasExactText(gone) {
		t.Error("the path of the chosen workspace is not shown")
	}
	if !w.HasText("busy · " + workingStatus) {
		t.Error("choosing a workspace hides the activity of another")
	}
	release()
	w.until("the end of the run", func() bool {
		view, err := f.back.overview(t.Context(), f.project, runtime.OverviewOptions{})
		return err == nil && len(view.Sessions) == 1 && view.Sessions[0].Status == ""
	})
}

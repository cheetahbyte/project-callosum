package runtime_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func linkedCheckout(t *testing.T, source, branch string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "linked")
	fixtureGit(t, source, "worktree", "add", "-q", "-b", branch, "--", path, "HEAD")
	return path
}

func overview(t *testing.T, rt *runtime.Runtime, opt runtime.OverviewOptions) runtime.ProjectOverview {
	t.Helper()
	view, err := rt.ReadProjectOverview(t.Context(), opt)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func checkoutAt(t *testing.T, view runtime.ProjectOverview, path string) runtime.ProjectCheckout {
	t.Helper()
	i := slices.IndexFunc(view.Workspaces, func(c runtime.ProjectCheckout) bool { return c.Path == path })
	if i < 0 {
		t.Fatalf("%s is not listed: %+v", path, view.Workspaces)
	}
	return view.Workspaces[i]
}

func TestOverviewKeepsDirectSessionsInTheirExactCheckouts(t *testing.T) {
	rt, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	linked := linkedCheckout(t, source, "feature")
	gateway := done(t)
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "Work in main", Model: gateway.model()})
	_, second := lifeComplete(t, reopen(data, linked), runtime.Request{Prompt: "Work in feature", Model: gateway.model()})
	requests := len(gateway.requests())

	for _, from := range []*runtime.Runtime{rt, reopen(data, linked), rt} {
		view := overview(t, from, runtime.OverviewOptions{})
		if len(view.Workspaces) != 2 || len(view.Sessions) != 2 || view.Next != "" {
			t.Fatalf("overview: %+v", view)
		}
		for i, want := range []struct{ id, title, path, branch string }{
			{second.ConversationID, "Work in feature", linked, "feature"},
			{first.ConversationID, "Work in main", source, "main"},
		} {
			got := view.Sessions[i]
			if got.ID != want.id || got.Title != want.title || got.Workspace != want.path || got.Checkout.Path != want.path || got.Checkout.Branch != want.branch || got.Status != "" {
				t.Errorf("session %d: %+v, want %+v", i, got, want)
			}
			place := checkoutAt(t, view, want.path)
			if place.Branch != want.branch || place.Sessions != 1 || place.Unavailable != "" || place.Identity == "" {
				t.Errorf("workspace: %+v, want %+v", place, want)
			}
			only := overview(t, from, runtime.OverviewOptions{Workspace: want.path})
			if len(only.Sessions) != 1 || only.Sessions[0].ID != want.id {
				t.Errorf("sessions of %s: %+v", want.path, only.Sessions)
			}
			if _, err := from.CheckProjectCheckout(t.Context(), place.Path, place.Identity); err != nil {
				t.Error(err)
			}
		}
	}
	if n := len(gateway.requests()); n != requests {
		t.Errorf("reading sent %d model requests", n-requests)
	}
	assistants, err := rt.ReadAssistants(t.Context())
	if err != nil || len(assistants.Assistants) != 0 {
		t.Errorf("assistants: %+v, %v", assistants, err)
	}
}

func TestOverviewShowsTheCurrentBranchOrDetachedCommit(t *testing.T) {
	rt, source, _ := host(t, runtime.Seams{})
	commitFixture(t, source)
	linked := linkedCheckout(t, source, "feature")
	listed := checkoutAt(t, overview(t, rt, runtime.OverviewOptions{}), linked)
	fixtureGit(t, linked, "switch", "-q", "-c", "renamed")
	now, err := rt.CheckProjectCheckout(t.Context(), linked, listed.Identity)
	if err != nil || now.Branch != "renamed" {
		t.Fatalf("after a switch: %+v, %v", now, err)
	}
	fixtureGit(t, linked, "switch", "-q", "--detach")
	now, err = rt.CheckProjectCheckout(t.Context(), linked, listed.Identity)
	if err != nil || now.Branch != "" || now.Commit != fixtureGit(t, linked, "rev-parse", "HEAD") {
		t.Fatalf("detached: %+v, %v", now, err)
	}
}

func TestReplacedCheckoutIsUnavailableButItsSessionReads(t *testing.T) {
	for name, replace := range map[string]func(t *testing.T, source, linked string){
		"missing": func(t *testing.T, _, _ string) { t.Helper() },
		"plain folder": func(t *testing.T, _, linked string) {
			t.Helper()
			if err := os.Mkdir(linked, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"other repository": func(t *testing.T, _, linked string) {
			t.Helper()
			if err := os.Mkdir(linked, 0o700); err != nil {
				t.Fatal(err)
			}
			commitFixture(t, linked)
		},
		"link to the project": func(t *testing.T, source, linked string) {
			t.Helper()
			if err := os.Symlink(source, linked); err != nil {
				t.Fatal(err)
			}
		},
		"other worktree of the project": func(t *testing.T, source, linked string) {
			t.Helper()
			other := linkedCheckout(t, source, "other")
			if err := os.Rename(other, linked); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			rt, source, data := host(t, runtime.Seams{})
			commitFixture(t, source)
			linked := linkedCheckout(t, source, "feature")
			gateway := done(t)
			_, saved := lifeComplete(t, reopen(data, linked), runtime.Request{Prompt: "Work in feature", Model: gateway.model()})
			listed := checkoutAt(t, overview(t, rt, runtime.OverviewOptions{}), linked)
			if err := os.Rename(linked, linked+".moved"); err != nil {
				t.Fatal(err)
			}
			replace(t, source, linked)

			view := overview(t, rt, runtime.OverviewOptions{})
			if got := checkoutAt(t, view, linked); got.Unavailable == "" || got.Sessions != 1 {
				t.Errorf("workspace: %+v", got)
			}
			if len(view.Sessions) != 1 || view.Sessions[0].ID != saved.ConversationID || view.Sessions[0].Checkout.Unavailable == "" {
				t.Errorf("sessions: %+v", view.Sessions)
			}
			shown, err := rt.ReadAnyConversation(t.Context(), saved.ConversationID)
			if err != nil || len(shown.Turns) != 1 {
				t.Errorf("saved session: %+v, %v", shown, err)
			}
			for _, identity := range []string{listed.Identity, ""} {
				if _, err = rt.CheckProjectCheckout(t.Context(), linked, identity); !errors.Is(err, runtime.ErrCheckoutUnavailable) {
					t.Errorf("check with identity %q: %v", identity, err)
				}
			}
			if got := checkoutAt(t, view, source); got.Unavailable != "" {
				t.Errorf("the other checkout: %+v", got)
			}
		})
	}
}

func TestCheckoutRecreatedAfterListingIsRefused(t *testing.T) {
	rt, source, _ := host(t, runtime.Seams{})
	commitFixture(t, source)
	linked := linkedCheckout(t, source, "feature")
	listed := checkoutAt(t, overview(t, rt, runtime.OverviewOptions{}), linked)
	fixtureGit(t, source, "worktree", "move", linked, linked+".moved")
	fixtureGit(t, source, "worktree", "add", "-q", "-b", "again", "--", linked, "HEAD")
	if _, err := rt.CheckProjectCheckout(t.Context(), linked, listed.Identity); !errors.Is(err, runtime.ErrCheckoutUnavailable) {
		t.Errorf("a new worktree at the same path passed as the listed one: %v", err)
	}
	foreign, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	commitFixture(t, foreign)
	if _, err = rt.CheckProjectCheckout(t.Context(), foreign, ""); !errors.Is(err, runtime.ErrCheckoutUnavailable) {
		t.Errorf("a checkout of another project passed: %v", err)
	}
}

func TestOverviewOfAMissingFolderKeepsItsSessions(t *testing.T) {
	rt, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	linked := linkedCheckout(t, source, "feature")
	project := createProject(t, rt)
	here := reopen(data, linked)
	if _, err := here.AttachToProject(t.Context(), project.ID); err != nil {
		t.Fatal(err)
	}
	_, saved := lifeComplete(t, here, runtime.Request{Prompt: "Work in feature", Model: done(t).model()})
	if err := os.RemoveAll(linked); err != nil {
		t.Fatal(err)
	}
	view := overview(t, here, runtime.OverviewOptions{})
	if view.ProjectID != project.ID || len(view.Sessions) != 1 || view.Sessions[0].ID != saved.ConversationID {
		t.Errorf("overview: %+v", view)
	}
	if checkoutAt(t, view, linked).Unavailable == "" || checkoutAt(t, view, source).Unavailable != "" {
		t.Errorf("workspaces: %+v", view.Workspaces)
	}
}

func TestOverviewPagesReachTheOldestSession(t *testing.T) {
	rt, source, _ := host(t, runtime.Seams{})
	commitFixture(t, source)
	gateway := done(t)
	const total = 103
	var oldest string
	for i := range total {
		_, accepted := lifeComplete(t, rt, runtime.Request{Prompt: fmt.Sprintf("Session %d", i), Model: gateway.model()})
		if i == 0 {
			oldest = accepted.ConversationID
		}
	}
	if all := overview(t, rt, runtime.OverviewOptions{}); len(all.Sessions) != total || all.Sessions[total-1].ID != oldest {
		t.Fatalf("uncapped read has %d sessions", len(all.Sessions))
	}
	seen := map[string]bool{}
	var last runtime.OverviewSession
	opt := runtime.OverviewOptions{Limit: 50}
	for {
		page := overview(t, rt, opt)
		for _, session := range page.Sessions {
			if seen[session.ID] {
				t.Fatalf("%s is on two pages", session.ID)
			}
			seen[session.ID], last = true, session
		}
		if page.Next == "" {
			break
		}
		opt.After = page.Next
	}
	if len(seen) != total || last.ID != oldest {
		t.Errorf("pages hold %d sessions ending in %+v", len(seen), last)
	}
	if _, err := rt.ReadProjectOverview(t.Context(), runtime.OverviewOptions{After: "nonsense"}); err == nil {
		t.Error("an invalid page was accepted")
	}
}

func TestOverviewIncludesAttachedCheckoutsAndExcludesMainChats(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := done(t)
	if _, err := s.crumbleRT.AssistantChat(deadline(t), s.assistant.ID, "Hello", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	if view := overview(t, s.crumbleRT, runtime.OverviewOptions{}); view.Name != "crumble" || len(view.Sessions) != 0 {
		t.Errorf("the main chat is a session: %+v", view)
	}

	rt, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	project := createProject(t, rt)
	attached, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	commitFixture(t, attached)
	if _, err = reopen(data, attached).AttachToProject(t.Context(), project.ID); err != nil {
		t.Fatal(err)
	}
	view := overview(t, rt, runtime.OverviewOptions{})
	if view.ProjectID != project.ID || view.Name != project.Name || len(view.Workspaces) != 2 || checkoutAt(t, view, attached).Unavailable != "" {
		t.Errorf("project: %+v", view)
	}
}

func TestOverviewShowsLiveAndWaitingSessions(t *testing.T) {
	s := setupTwoProjects(t)
	reached, release := make(chan struct{}), make(chan struct{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n > 0 {
			return answer("Finished")
		}
		close(reached)
		<-release
		return calls(callBlock("decision", "ask_user", `{"question":"Which branch?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`))
	})
	ctx := deadline(t)
	finished := make(chan error, 1)
	go func() {
		_, _, err := s.crumbleRT.AssignWork(ctx, s.crumble.ID, s.assistant.ID, "Ask me", runtime.AgentRunOptions{Model: gateway.model(), Questions: true})
		finished <- err
	}()
	select {
	case <-reached:
	case err := <-finished:
		t.Fatalf("ended early: %v", err)
	}
	status := func() string {
		t.Helper()
		view := overview(t, s.crumbleRT, runtime.OverviewOptions{})
		if len(view.Sessions) != 1 {
			t.Fatalf("sessions: %+v", view.Sessions)
		}
		return view.Sessions[0].Status
	}
	if got := status(); got != runtime.SessionLive {
		t.Errorf("running: %q", got)
	}
	close(release)
	q := waitUserQuestion(ctx, t, s.crumbleRT, finished)
	if got := status(); got != runtime.SessionWaiting {
		t.Errorf("asking: %q", got)
	}
	if err := s.crumbleRT.AnswerUserQuestion(ctx, q.ID, runtime.UserAnswer{OptionID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "" {
		t.Errorf("finished: %q", got)
	}
}

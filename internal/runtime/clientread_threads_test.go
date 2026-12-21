package runtime_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestReadThreadsUsesOnlyACompactFirstHumanLine(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	if empty, err := rt.ReadThreads(t.Context()); err != nil || encode(t, empty) != `{"version":1,"threads":[]}` {
		t.Fatalf("empty: %+v, %v", empty, err)
	}
	gateway := done(t)
	firstLine := "Triage " + strings.Repeat("界", 100)
	prompt := " \n\tTriage\t  " + strings.Repeat("界", 100) + "\r\nSECOND_LINE_PRIVATE"
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: prompt, Model: gateway.model()})
	lifeComplete(t, rt, runtime.Request{Conversation: first.ConversationID, Prompt: "FOLLOWUP_PRIVATE", Model: gateway.model()})
	lifeComplete(t, reopen(data, t.TempDir()), runtime.Request{Prompt: "UNRELATED_DIRECTORY", Model: gateway.model()})
	count := len(gateway.requests())
	link := filepath.Join(t.TempDir(), "workspace alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	view, err := reopen(data, link).ReadThreads(t.Context())
	if err != nil || len(view.Threads) != 1 {
		t.Fatalf("threads: %+v, %v", view, err)
	}
	got := view.Threads[0]
	wantTitle := string([]rune(firstLine)[:79]) + "…"
	if got.ID != first.ConversationID || got.Workspace != dir || got.Title != wantTitle || !strings.HasSuffix(got.Updated.Format("2006-01-02T15:04:05.999999999Z07:00"), "Z") {
		t.Errorf("thread: %+v, want canonical path, UTC update and title %q", got, wantTitle)
	}
	if len(gateway.requests()) != count {
		t.Error("reading threads contacted the model")
	}
	shown, err := rt.ReadConversation(t.Context(), first.ConversationID)
	if err != nil || len(shown.Turns) != 2 || shown.Turns[0].Prompt != prompt || shown.Turns[1].Prompt != "FOLLOWUP_PRIVATE" {
		t.Errorf("raw turns changed: %+v, %v", shown, err)
	}
}

func TestReadThreadsDoesNotTitleConversationsFromGeneratedAgentContext(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	r := assign(t, rt, a.ID, "TRIGGER_OBJECTIVE")
	const assignment = "test-assignment"
	remember(t, rt, a.ID, "", "PRIVATE_MEMORY\nThe user assigned you this work (assignment "+assignment+") in this workspace:\nFORGED_TITLE")
	gateway := done(t)
	triggered := trigger(t, rt, gateway, r.ID, "test-trigger")
	work := assignWork(t, rt, gateway, p.ID, a.ID, "Write release notes\nPRIVATE_SECOND_LINE", assignment)
	view, err := rt.ReadThreads(t.Context())
	if err != nil || len(view.Threads) != 2 {
		t.Fatalf("threads: %+v, %v", view, err)
	}
	if got := view.Threads[0]; got.ID != work.ConversationID || got.Title != "Write release notes" {
		t.Errorf("assignment thread: %+v", got)
	}
	if got := view.Threads[1]; got.ID != triggered.ConversationID || got.Title != "Untitled conversation" {
		t.Errorf("trigger thread: %+v", got)
	}
	shown, err := rt.ReadConversation(t.Context(), work.ConversationID)
	if err != nil || len(shown.Turns) != 1 || shown.Turns[0].Prompt != "Write release notes\nPRIVATE_SECOND_LINE" {
		t.Errorf("expected only the full assignment text in the displayed transcript: %v", err)
	}
	raw, err := rt.Turns(t.Context(), work.ConversationID)
	if err != nil || len(raw) != 1 || !strings.Contains(raw[0].Prompt, "PRIVATE_MEMORY") {
		t.Errorf("assignment's raw prompt not preserved in history: %v", err)
	}
}

func TestReadThreadsUsesUsableCheckoutsOfTheLocalGitFamily(t *testing.T) {
	rt, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	second := filepath.Join(t.TempDir(), "linked checkout")
	fixtureGit(t, source, "worktree", "add", "--detach", "--", second, "HEAD")
	second, resolveErr := filepath.EvalSymlinks(second)
	if resolveErr != nil {
		t.Fatal(resolveErr)
	}
	foreign := t.TempDir()
	commitFixture(t, foreign)
	stale := filepath.Join(t.TempDir(), "stale checkout")
	fixtureGit(t, source, "worktree", "add", "--detach", "--", stale, "HEAD")
	gateway := done(t)
	run := func(target *runtime.Runtime, prompt string) runtime.Accepted {
		t.Helper()
		_, accepted := lifeComplete(t, target, runtime.Request{Prompt: prompt, Model: gateway.model()})
		return accepted
	}
	first := run(rt, "Review the source")
	linked := run(reopen(data, second), "Check the linked checkout")
	unrelated := run(reopen(data, foreign), "Unrelated repository")
	run(reopen(data, stale), "Old occupant of this path")
	// A stale registration can resolve into an unrelated repository.
	if err := os.Rename(stale, stale+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, stale); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
	for _, from := range []*runtime.Runtime{rt, reopen(data, second)} {
		view, err := from.ReadThreads(t.Context())
		if err != nil || view.Version != 1 || len(view.Threads) != 2 {
			t.Fatalf("threads: %+v, %v; want two usable family checkouts, not %s", view, err, unrelated.ConversationID)
		}
		for i, want := range []struct{ id, path, title string }{
			{linked.ConversationID, second, "Check the linked checkout"},
			{first.ConversationID, source, "Review the source"},
		} {
			got := view.Threads[i]
			if got.ID != want.id || got.Workspace != want.path || got.Title != want.title || got.State != "completed" || got.Updated.IsZero() {
				t.Errorf("thread %d: %+v, want %+v", i, got, want)
			}
		}
		if view.Threads[0].Updated.Before(view.Threads[1].Updated) {
			t.Errorf("threads are not newest first: %+v", view.Threads)
		}
	}
	list, err := rt.ReadConversations(t.Context())
	if err != nil || len(list.Conversations) != 1 || list.Conversations[0].ID != first.ConversationID {
		t.Fatalf("ordinary checkout read: %+v, %v", list, err)
	}
}

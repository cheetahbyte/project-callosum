//go:build darwin || linux

package hosted_test

import (
	"fmt"
	"path/filepath"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPublicClientPagesThroughOneWorkspacesWholeHistory(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(_ int, s *somaSession) {
		s.start()
		<-s.f.dispatched // nobody else reads the signal, and it blocks after a few
		s.answer("Done.")
	})
	e.serve(e.runtime(runtime.Seams{}))
	other := *e
	other.workspace, _ = filepath.EvalSymlinks(t.TempDir())
	other.path, _ = client.SocketPath(e.dataDir, other.workspace)
	other.serve(other.runtime(runtime.Seams{}))
	c, elsewhere := e.open(ctx, callosum.Options{}), other.open(ctx, callosum.Options{})
	say := func(c *callosum.Client, id, prompt, conversation string) string {
		run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: id, Prompt: prompt, ConversationID: conversation}).Run
		var s screen
		if err := s.follow(ctx, c, run.RunID, callosum.Latest(), nil); err != nil {
			t.Fatal(err)
		}
		return run.ConversationID
	}

	const total = 105
	ids := make([]string, total)
	for i := range total {
		ids[i] = say(c, fmt.Sprintf("req-%d", i), fmt.Sprintf("Prompt %d", i), "")
	}
	foreign := say(elsewhere, "req-other", "Elsewhere", "")

	var listed []callosum.ConversationSummary
	opts := callosum.ConversationsOptions{Limit: 40}
	for pages := 1; ; pages++ {
		page, err := c.ListConversations(ctx, opts)
		if err != nil || len(page.Conversations) > 40 {
			t.Fatalf("page %d = %d conversations, %v", pages, len(page.Conversations), err)
		}
		listed = append(listed, page.Conversations...)
		if pages == 1 {
			say(c, "req-again", "Again", ids[0]) // the oldest one moves to the front
		}
		if opts.After = page.Next; opts.After == "" {
			if pages != 3 {
				t.Errorf("%d pages, want 3", pages)
			}
			break
		}
	}
	if len(listed) != total-1 {
		t.Fatalf("listed %d conversations, want all but the one that moved", len(listed))
	}
	for i, got := range listed {
		n := total - 1 - i
		if got.ID != ids[n] || got.Title != fmt.Sprintf("Prompt %d", n) || got.Workspace != e.workspace || got.State != "completed" || got.Project == "" || got.Updated.IsZero() {
			t.Fatalf("conversation %d = %s, want %s", i, dump(got), ids[n])
		}
	}
	first, err := c.ListConversations(ctx, callosum.ConversationsOptions{Limit: 1})
	if err != nil || len(first.Conversations) != 1 || first.Conversations[0].ID != ids[0] || first.Next == "" {
		t.Errorf("listing again = %s, %v; want the conversation that moved first", dump(first), err)
	}

	there, err := c.ListConversations(ctx, callosum.ConversationsOptions{Workspace: other.workspace})
	if err != nil || len(there.Conversations) != 1 || there.Conversations[0].ID != foreign || there.Next != "" {
		t.Errorf("another workspace = %s, %v; want its one conversation", dump(there), err)
	}
	gone, err := c.ListConversations(ctx, callosum.ConversationsOptions{Workspace: filepath.Join(e.workspace, "gone")})
	if err != nil || len(gone.Conversations) != 0 || gone.Next != "" {
		t.Errorf("an unknown workspace = %s, %v; want none", dump(gone), err)
	}
	for name, bad := range map[string]callosum.ConversationsOptions{"limit": {Limit: 501}, "position": {After: "x"}} {
		if _, err = c.ListConversations(ctx, bad); !callosum.IsCode(err, callosum.CodeInvalidRequest) {
			t.Errorf("bad %s = %v, want %s", name, err, callosum.CodeInvalidRequest)
		}
	}
	if recent, recentErr := c.Conversations(ctx); recentErr != nil || len(recent) != 100 {
		t.Errorf("Conversations = %d, %v; want its 100 unchanged", len(recent), recentErr)
	}
}

func TestHistoryPagesLeaveOutAssistantChats(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Hi.")
	})
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	local := client.New(e.path)
	ada := createHosted(ctx, t, rt, "ada")
	chat := say(ctx, t, local, ada.ID, "hello", "Hi")
	endHostedTurn(ctx, t, local, chat.RunID, "Hi.")
	rec, err := rt.RunRecord(ctx, chat.RunID)
	if err != nil {
		t.Fatal(err)
	}
	page, err := e.open(ctx, callosum.Options{}).ListConversations(ctx, callosum.ConversationsOptions{Workspace: rec.Workspace})
	if err != nil || len(page.Conversations) != 0 {
		t.Errorf("the assistant's own directory lists %s, %v; want nothing", dump(page), err)
	}
}

//go:build darwin || linux

package hosted_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestHostedSideChatContinuesInAPlacedCheckoutAndAfterRestart(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			if s.wait(gate) {
				s.answer("Parent done.")
			}
		case 1:
			s.answer("Side one.")
		case 2:
			s.answer("Side two.")
		default:
			s.answer("Side three.")
		}
	})
	codingRepo(t, e.workspace)
	rt := e.runtime(runtime.Seams{})
	if _, err := rt.CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	h := e.serve(rt)
	c := client.New(e.path)
	started, err := c.Start(ctx, wire.StartRequest{RequestID: "parent", Prompt: "work", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	parent := started.Run
	<-e.f.dispatched

	opened, err := c.Start(ctx, wire.StartRequest{RequestID: "side-1", Prompt: "side one", ConversationID: parent.ConversationID, FollowUpDuring: parent.RunID, NextTurn: new(bool)})
	if err != nil || opened.Run.SideOf != parent.RunID {
		t.Fatalf("side chat = %+v, %v", opened, err)
	}
	endHostedTurn(ctx, t, c, opened.Run.RunID, "Side one.")
	second := wire.StartRequest{RequestID: "side-2", Prompt: "side two", ConversationID: opened.Run.ConversationID, ExpectedRunID: opened.Run.RunID}
	next, err := c.Start(ctx, second)
	if err != nil || next.Run.ConversationID != opened.Run.ConversationID || next.Run.SideOf != parent.RunID || next.Run.Workspace != parent.Workspace {
		t.Fatalf("side continuation = %+v, %v", next, err)
	}
	endHostedTurn(ctx, t, c, next.Run.RunID, "Side two.")
	if working, snapErr := c.Snapshot(ctx, parent.RunID); snapErr != nil || working.Status != wire.StatusActive {
		t.Fatalf("parent = %+v, %v", working, snapErr)
	}
	release(ctx, t, gate)
	endHostedTurn(ctx, t, c, parent.RunID, "Parent done.")
	if err = h.stop(); err != nil {
		t.Fatal(err)
	}

	e.serve(e.runtime(runtime.Seams{}))
	c = client.New(e.path)
	saved, err := c.Conversation(ctx, opened.Run.ConversationID)
	if err != nil || !saved.Saved || saved.RunID != next.Run.RunID || saved.SideOf != parent.RunID || saved.Text != "Side two." {
		t.Fatalf("reopened side chat = %+v, %v", saved, err)
	}
	dup, err := c.Start(ctx, second)
	if err != nil || !dup.Duplicate || dup.Run.RunID != next.Run.RunID {
		t.Fatalf("resent side turn = %+v, %v", dup, err)
	}
	third, err := c.Start(ctx, wire.StartRequest{RequestID: "side-3", Prompt: "side three", ConversationID: opened.Run.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	endHostedTurn(ctx, t, c, third.Run.RunID, "Side three.")
	rec, err := rt.RunRecord(ctx, third.Run.RunID)
	if err != nil || rec.Tools || rec.SideOf != parent.RunID {
		t.Errorf("side turn after restart = %+v, %v", rec, err)
	}
	e.wantModelRequests(4)
}

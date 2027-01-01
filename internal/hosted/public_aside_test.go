//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPublicAsideIdleBusyAndCancelled(t *testing.T) {
	ctx := testCtx(t)
	gate, cancelled := make(chan struct{}), make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.answer("First.")
		case 1:
			s.answer("Idle aside.")
		case 2:
			if s.wait(gate) {
				s.answer("Second.")
			}
		case 3:
			s.answer("Busy aside.")
		default:
			s.wait(cancelled)
		}
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	dispatched := func() {
		t.Helper()
		select {
		case <-e.f.dispatched:
		case <-ctx.Done():
			t.Fatal("no model request")
		}
	}
	finish := func(runID, text string) {
		t.Helper()
		var s screen
		if err := s.follow(ctx, c, runID, callosum.Latest(), nil); err != nil {
			t.Fatal(err)
		}
		wantScreen(t, &s, runID, text, "completed")
	}
	aside := func(conversation, question, want string) {
		t.Helper()
		view, err := c.Aside(ctx, conversation, question)
		if err != nil || view.Text != want || view.Result == nil || view.Result.Outcome != "completed" {
			t.Fatalf("aside = %s, %v", dump(view), err)
		}
		dispatched()
	}

	first := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "first", Prompt: "one"}).Run
	dispatched()
	finish(first.RunID, "First.")
	aside(first.ConversationID, "idle?", "Idle aside.")

	second := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "second", Prompt: "two", ConversationID: first.ConversationID}).Run
	dispatched()
	aside(first.ConversationID, "busy?", "Busy aside.")

	side, stop := context.WithCancel(ctx)
	defer stop()
	failed := make(chan error, 1)
	go func() {
		_, err := c.Aside(side, first.ConversationID, "never mind")
		failed <- err
	}()
	dispatched()
	active, listErr := c.ActiveRuns(ctx)
	if listErr != nil {
		t.Fatal(listErr)
	}
	var sideID string
	for _, run := range active {
		if run.RunID != second.RunID {
			sideID = run.RunID
		}
	}
	if sideID == "" {
		t.Fatal("side question is not active")
	}
	stop()
	if err := <-failed; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled aside = %v", err)
	}
	close(cancelled)
	var stopped screen
	if err := stopped.follow(ctx, c, sideID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &stopped, sideID, "", "cancelled")
	if run, err := c.Run(ctx, second.RunID); err != nil || run.Status != callosum.StatusActive {
		t.Fatalf("primary after the asides = %s, %v", dump(run), err)
	}
	close(gate)
	finish(second.RunID, "Second.")

	page, err := c.ListConversations(ctx, callosum.ConversationsOptions{})
	if err != nil || len(page.Conversations) != 4 {
		t.Fatalf("history = %s, %v", dump(page), err)
	}
	for _, s := range page.Conversations {
		if want := map[bool]string{false: first.ConversationID}[s.ID == first.ConversationID]; s.SideOf != want {
			t.Errorf("conversation %s is a side of %q, want %q", s.ID, s.SideOf, want)
		}
		if s.Title == "never mind" && s.State != "cancelled" {
			t.Errorf("cancelled aside ended %s", s.State)
		}
	}
}

//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPublicClientCompactsAndHandsOff(t *testing.T) {
	ctx := testCtx(t)
	long := strings.Repeat("long answer ", 300)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		s.answer([]string{long, "SHORT", "after", "HANDOFF", "continued"}[n])
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := func(req callosum.StartRequest) callosum.Snapshot {
		t.Helper()
		started := publicStart(ctx, t, c, req).Run
		var s screen
		if err := s.follow(ctx, c, started.RunID, callosum.Latest(), nil); err != nil {
			t.Fatal(err)
		}
		return started
	}
	first := run(callosum.StartRequest{RequestID: "r1", Prompt: "one"})
	got, err := c.Compact(ctx, first.ConversationID, callosum.TransferRequest{Instructions: "focus"})
	if err != nil || got.Summary != "SHORT" || got.ThroughRunID != first.RunID || got.AfterBytes >= got.BeforeBytes {
		t.Fatalf("compaction = %s, %v", dump(got), err)
	}
	_, err = c.Compact(ctx, first.ConversationID, callosum.TransferRequest{})
	wantCode(t, "compacting twice", err, callosum.CodeInvalidRequest)
	_, err = c.Compact(ctx, "ffffffffffffffffffffffffffffffff", callosum.TransferRequest{})
	wantCode(t, "compacting nothing", err, callosum.CodeUnknownConversation)
	run(callosum.StartRequest{RequestID: "r2", Prompt: "two", ConversationID: first.ConversationID})

	summary, err := c.SummarizeHandoff(ctx, first.ConversationID, callosum.TransferRequest{})
	if err != nil || summary != "HANDOFF" {
		t.Fatalf("handoff summary = %q, %v", summary, err)
	}
	next := run(callosum.StartRequest{RequestID: "r3", Prompt: "go on", HandoffOf: first.ConversationID, HandoffSummary: summary})
	if next.ConversationID == first.ConversationID || next.HandoffOf != first.ConversationID {
		t.Errorf("handoff = %s", dump(next))
	}
	page, err := c.Turns(ctx, first.ConversationID, callosum.TurnsOptions{})
	if err != nil || len(page.Turns) != 2 || page.Turns[0].Answer != long || !page.Turns[0].Compacted || page.Turns[1].Compacted {
		t.Errorf("turns = %s, %v", dump(page), err)
	}
}

func TestDisconnectingCancelsACompaction(t *testing.T) {
	ctx := testCtx(t)
	entered := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 1 {
			close(entered)
			s.wait(nil)
			return
		}
		s.answer(strings.Repeat("long answer ", 300))
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	first := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r1", Prompt: "one"}).Run
	var s screen
	if err := s.follow(ctx, c, first.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	before, err := c.ContextUsage(ctx, first.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	stop, cancel := context.WithCancel(ctx)
	go func() { <-entered; cancel() }()
	if _, err = c.Compact(stop, first.ConversationID, callosum.TransferRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	select {
	case <-e.f.aborts:
	case <-ctx.Done():
		t.Fatal("the model request went on")
	}
	if after, err := c.ContextUsage(ctx, first.ConversationID); err != nil || after.Bytes != before.Bytes {
		t.Errorf("context = %s, %v", dump(after), err)
	}
}

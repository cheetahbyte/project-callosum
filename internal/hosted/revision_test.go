//go:build darwin || linux

package hosted_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestConversationRevisionAcrossClientsAndRestart(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("answer") })
	h := e.serve(e.runtime(runtime.Seams{}))
	a, b := client.New(e.path), client.New(e.path)
	first := start(ctx, t, a, "first", "one")
	collectAll(ctx, t, a, first.RunID, client.Latest())
	snap, err := b.Conversation(ctx, first.ConversationID)
	if err != nil || snap.RunID != first.RunID || snap.Status != wire.StatusEnded || snap.Text != "answer" {
		t.Fatalf("conversation = %+v, %v; want the ended first run", snap, err)
	}
	_, err = b.Conversation(ctx, first.ConversationID[:8])
	wantCode(t, "conversation prefix", err, wire.CodeUnknownConversation)

	pin := wire.StartRequest{RequestID: "pinned", ConversationID: first.ConversationID, ExpectedRunID: first.RunID, Prompt: "two"}
	second, err := b.Start(ctx, pin)
	if err != nil || second.Duplicate || second.Run.ConversationID != first.ConversationID || second.Run.RunID == first.RunID {
		t.Fatalf("pinned turn = %+v, %v; want a new run in the same conversation", second, err)
	}
	collectAll(ctx, t, a, second.Run.RunID, client.Latest())
	stale := pin
	stale.RequestID = "stale"
	_, err = a.Start(ctx, stale)
	wantCode(t, "stale revision", err, wire.CodeStaleRevision)
	changed := pin
	changed.ExpectedRunID = second.Run.RunID
	_, err = a.Start(ctx, changed)
	wantCode(t, "changed pin", err, wire.CodeRequestConflict)

	if err = h.stop(); err != nil {
		t.Fatalf("stop before restart: %v", err)
	}
	e.serve(e.runtime(runtime.Seams{}))
	snap, err = b.Conversation(ctx, first.ConversationID)
	if err != nil || snap.RunID != second.Run.RunID || !snap.Saved || snap.Text != "answer" {
		t.Fatalf("conversation after restart = %+v, %v; want saved second run", snap, err)
	}
	dup, err := b.Start(ctx, pin)
	if err != nil || !dup.Duplicate || dup.Run.RunID != second.Run.RunID {
		t.Fatalf("pinned receipt after restart = %+v, %v", dup, err)
	}
	_, err = b.Start(ctx, changed)
	wantCode(t, "changed pin after restart", err, wire.CodeRequestConflict)
	_, err = b.Start(ctx, stale)
	wantCode(t, "stale revision after restart", err, wire.CodeStaleRevision)
	e.wantModelRequests(2)
}

//go:build darwin || linux

package hosted_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestHostedModelSwitchReceiptSurvivesRestart(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("answer") })
	h := e.serve(e.runtime(runtime.Seams{}))
	a := client.New(e.path)
	first := start(ctx, t, a, "first", "one")
	collectAll(ctx, t, a, first.RunID, client.Latest())
	switchTo := wire.StartRequest{
		RequestID: "switch", Prompt: "two", ConversationID: first.ConversationID, ExpectedRunID: first.RunID,
		Upstream: "alternate", Model: "other-model",
	}
	second, err := a.Start(ctx, switchTo)
	if err != nil || second.Duplicate || second.Run.ConversationID != first.ConversationID || second.Run.RunID == first.RunID ||
		second.Run.Upstream != "alternate" || second.Run.Model != "other-model" {
		t.Fatalf("switch = %+v, %v; want a new run at alternate/other-model in the same conversation", second, err)
	}
	collectAll(ctx, t, a, second.Run.RunID, client.Latest())
	next := wire.StartRequest{RequestID: "inherit", Prompt: "three", ConversationID: first.ConversationID}
	third, err := a.Start(ctx, next)
	if err != nil || third.Run.Upstream != "alternate" || third.Run.Model != "other-model" {
		t.Fatalf("no selection = %+v, %v; want the last saved target", third, err)
	}
	collectAll(ctx, t, a, third.Run.RunID, client.Latest())
	back := wire.StartRequest{RequestID: "switch-back", Prompt: "four", ConversationID: first.ConversationID, Upstream: "scripted", Model: "test-model"}
	fourth, err := a.Start(ctx, back)
	if err != nil || fourth.Run.Upstream != "scripted" || fourth.Run.Model != "test-model" {
		t.Fatalf("switch back = %+v, %v; want scripted/test-model", fourth, err)
	}
	collectAll(ctx, t, a, fourth.Run.RunID, client.Latest())

	if stopErr := h.stop(); stopErr != nil {
		t.Fatalf("stop before restart: %v", stopErr)
	}
	e.serve(e.runtime(runtime.Seams{}))
	b := client.New(e.path)
	old, err := b.Snapshot(ctx, first.RunID)
	if err != nil || !old.Saved || old.Upstream != "scripted" || old.Model != "test-model" {
		t.Fatalf("original run after restart = %+v, %v; want original attribution", old, err)
	}
	dup, err := b.Start(ctx, switchTo)
	if err != nil || !dup.Duplicate || !dup.Run.Saved || dup.Run.RunID != second.Run.RunID ||
		dup.Run.Upstream != "alternate" || dup.Run.Model != "other-model" {
		t.Fatalf("retry after restart = %+v, %v; want the saved switched run as a duplicate", dup, err)
	}
	dup, err = b.Start(ctx, next)
	if err != nil || !dup.Duplicate || dup.Run.RunID != third.Run.RunID || dup.Run.Upstream != "alternate" || dup.Run.Model != "other-model" {
		t.Fatalf("retry without a selection = %+v, %v; want the original inherited target", dup, err)
	}
	for _, tc := range []struct{ field, upstream, model, effort string }{
		{"upstream", "scripted", "other-model", ""},
		{"model", "alternate", "test-model", ""},
		{"effort", "alternate", "other-model", "high"},
		{"omitted selection", "", "", ""},
	} {
		changed := switchTo
		changed.Upstream, changed.Model, changed.Effort = tc.upstream, tc.model, tc.effort
		_, err := b.Start(ctx, changed)
		wantCode(t, "changed "+tc.field+" after restart", err, wire.CodeRequestConflict)
	}
	e.wantModelRequests(4)
}

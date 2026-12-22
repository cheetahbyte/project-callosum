package runtime_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestReadConversationReportsContextUsage(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("a saved answer") })
	var first events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "hello", Model: gateway.model()}, first.observe); err != nil {
		t.Fatal(err)
	}
	id := first.accepted(t).ConversationID
	usage := func() runtime.ContextUsage {
		t.Helper()
		view, err := rt.ReadConversation(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Context == nil {
			t.Fatal("no context usage")
		}
		// The same figures the terminal reports for a continuation.
		want, err := rt.Context(t.Context(), id, 0)
		if err != nil {
			t.Fatal(err)
		}
		if view.Context.Bytes != want.Bytes || view.Context.Limit != want.Limit {
			t.Errorf("usage = %+v, want %d of %d", *view.Context, want.Bytes, want.Limit)
		}
		return *view.Context
	}
	before := usage()
	if before.Bytes <= 0 || before.Bytes >= before.Limit {
		t.Fatalf("usage = %+v, want part of the limit", before)
	}
	var second events
	if _, err := rt.Run(deadline(t), runtime.Request{Conversation: id, Prompt: "and again", Model: gateway.model()}, second.observe); err != nil {
		t.Fatal(err)
	}
	if after := usage(); after.Bytes <= before.Bytes {
		t.Errorf("usage after a second turn = %d bytes, want more than %d", after.Bytes, before.Bytes)
	}
}

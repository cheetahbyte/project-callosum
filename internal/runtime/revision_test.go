package runtime_test

import (
	"errors"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPinnedTurnCompetingWriters(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "first", Model: gateway.model()})
	next := runtime.Request{Prompt: lifeHold, Model: gateway.model(), Conversation: first.ConversationID,
		NextTurn: true, ExpectedRunID: first.RunID, RequestID: "pinned"}
	working := lifeStart(t, rt, next, g)
	second := working.seen.accepted(t)
	if second.FollowsRunID != first.RunID {
		t.Fatalf("continuation = %+v, want predecessor %s", second, first.RunID)
	}
	_, err := rt.Run(deadline(t), next, nil)
	if got := lifeRefusal(t, err, runtime.RefusedDuplicate); got.RunID != second.RunID {
		t.Fatalf("duplicate = %+v, want in-flight run %s", got, second.RunID)
	}
	next.RequestID = "competing"
	_, err = rt.Run(deadline(t), next, nil)
	if got := lifeRefusal(t, err, runtime.RefusedConversationLive); got.RunID != second.RunID {
		t.Fatalf("busy refusal = %+v, want run %s", got, second.RunID)
	}
	if _, finishErr := working.finish(t, g); finishErr != nil {
		t.Fatal(finishErr)
	}
	_, err = rt.Run(deadline(t), next, nil)
	if !errors.Is(err, runtime.ErrStaleRevision) {
		t.Fatalf("old pin after competing turn settled: %v", err)
	}
	if sent := len(gateway.requests()); sent != 2 {
		t.Fatalf("model requests = %d, want two", sent)
	}
}

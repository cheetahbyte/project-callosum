package inference

import (
	"encoding/json"
	"errors"
	"testing"
)

const wantSteerLabel = "[Callosum steering s1 from the user; it revises the objective of this work]\nrevise"

// TestRetainedSteeringWithoutAReplyFollowsTheReplies rebuilds steering whose
// request has no committed reply after the replies, before the ending note.
func TestRetainedSteeringWithoutAReplyFollowsTheReplies(t *testing.T) {
	prior := []Turn{{
		Prompt: "task", Outcome: "failed", Retained: true,
		Replies: []PriorReply{{Text: "looking", Calls: []PriorCall{
			{CallID: "c1", Name: "read", Tool: "read", Arguments: json.RawMessage(`{"path":"a"}`), State: CallConfirmed, Result: &PriorResult{Content: "A"}},
		}}},
		Steering: []PriorSteering{{ID: "s1", Text: "revise", Before: 1}},
	}}
	assertMessages(t, continueWith(t, prior), []msgView{
		userV("task"),
		assistantV(textB("looking"), callB("c1", "read", `{"path":"a"}`)),
		resultV("c1", "read", "A", false),
		userV(wantSteerLabel),
		assistantV(textB(wantEnding("failed"))),
		userV("next"),
	})
}

// TestFollowUpSnapshotPrecedesItsPromptAndCounts sends a follow-up turn's
// snapshot before its prompt in the same message and counts it against the
// context limit.
func TestFollowUpSnapshotPrecedesItsPromptAndCounts(t *testing.T) {
	prior := []Turn{{Snapshot: "SNAP", Prompt: "q", Answer: "a", Outcome: "completed"}}
	assertMessages(t, continueWith(t, prior), []msgView{
		{Role: "user", Blocks: []blockView{textB("SNAP"), textB("q")}}, assistantV(textB("a")), userV("next"),
	})
	size := len("SNAP") + len("question")
	if err := CheckSnapshotContext(size, nil, "SNAP", "question"); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	var le *LimitError
	if err := CheckSnapshotContext(size-1, nil, "SNAP", "question"); !errors.As(err, &le) || le.Size != size {
		t.Fatalf("over the limit: %v", err)
	}
}

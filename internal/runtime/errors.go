package runtime

import (
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// RefusalReason names why a request was not admitted.
type RefusalReason string

// Refusal reasons.
const (
	// RefusedDuplicate: the request ID was already accepted as RunID in
	// ConversationID, which ended with Outcome.
	RefusedDuplicate RefusalReason = "duplicate"
	// RefusedUnavailable: the history of Conversation or HandoffOf could
	// not be opened (Err).
	RefusedUnavailable RefusalReason = "unavailable"
	// RefusedHandoffLive: HandoffOf is working in RunID.
	RefusedHandoffLive RefusalReason = "handoff_live"
	// RefusedHandoff: HandoffOf cannot be handed off. Handoff and Limit
	// are set when the record does not fit, RunID and Detail when an
	// earlier run is unusable, Detail alone for a record problem, Settling
	// when its work or delegated runs have not settled.
	RefusedHandoff RefusalReason = "handoff"
	// RefusedFollowUpOptions: Conversation is working in RunID, so the
	// message is a text-only follow-up, which takes no budget, retention or MCP.
	RefusedFollowUpOptions RefusalReason = "follow_up_options"
	// RefusedFollowUp: the follow-up during RunID was not accepted (Err),
	// also when RunID was pinned and is not the conversation's live run.
	RefusedFollowUp RefusalReason = "follow_up"
	// RefusedConversationLive: Conversation is working in RunID and the
	// request asked for its next turn only (NextTurn or a target change).
	RefusedConversationLive RefusalReason = "conversation_live"
	// RefusedQueuePending: Conversation has queued or held messages, which
	// come before any other turn (spec 0093).
	RefusedQueuePending RefusalReason = "queue_pending"
	// RefusedAsk: the side question during RunID was not accepted (Err).
	RefusedAsk RefusalReason = "ask"
	// RefusedEarlierRun: earlier run RunID of Conversation is unusable
	// (Detail).
	RefusedEarlierRun RefusalReason = "earlier_run"
	// RefusedContext: the context would exceed the limit (Limit), with
	// GuidanceBytes of project guidance and SkillBytes of skill text.
	// Conversation is empty for a new one.
	RefusedContext RefusalReason = "context"
	// RefusedRecord: the context of Conversation cannot be rebuilt (Detail).
	RefusedRecord RefusalReason = "record"
	// RefusedModel: a side question names a different model than RunID
	// used (Detail).
	RefusedModel RefusalReason = "model"
	// RefusedEffort: the reasoning effort is not supported by the model or
	// could not be verified (Detail). It is never replaced or dropped.
	RefusedEffort RefusalReason = "effort"
	// RefusedSkill: Skill cannot be activated (Detail): it was absent
	// from the searched roots or unusable. No part of the selection was sent.
	RefusedSkill RefusalReason = "skill"
)

// RefusalError reports that a request was valid but not admitted. Nothing was
// sent to a model and no run started. Only the fields its Reason names are
// set; every text is safe to show.
type RefusalError struct {
	Reason RefusalReason
	// Conversation and HandoffOf are as the request named them.
	Conversation string
	HandoffOf    string
	RunID        string
	// ConversationID and Outcome describe a duplicate's earlier run.
	ConversationID string
	Outcome        string
	Detail         string
	Limit          *inference.LimitError
	Handoff        *HandoffSizes
	PromptBytes    int
	GuidanceBytes  int
	SkillBytes     int
	Skill          string
	Settling       bool
	Err            error
}

func (e *RefusalError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("request refused (%s): %v; nothing was sent", e.Reason, e.Err)
	}
	return fmt.Sprintf("request refused (%s); nothing was sent", e.Reason)
}

func (e *RefusalError) Unwrap() error { return e.Err }

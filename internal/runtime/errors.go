package runtime

import (
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// RefusalReason names why a request was not admitted.
type RefusalReason string

const (
	RefusedDuplicate        RefusalReason = "duplicate"
	RefusedUnavailable      RefusalReason = "unavailable"
	RefusedHandoffLive      RefusalReason = "handoff_live"
	RefusedHandoff          RefusalReason = "handoff"
	RefusedFollowUpOptions  RefusalReason = "follow_up_options"
	RefusedFollowUp         RefusalReason = "follow_up"
	RefusedConversationLive RefusalReason = "conversation_live"
	RefusedQueuePending     RefusalReason = "queue_pending"
	RefusedAsk              RefusalReason = "ask"
	RefusedEarlierRun       RefusalReason = "earlier_run"
	RefusedContext          RefusalReason = "context"
	RefusedRecord           RefusalReason = "record"
	RefusedModel            RefusalReason = "model"
	RefusedEffort           RefusalReason = "effort"
	RefusedSkill            RefusalReason = "skill"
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

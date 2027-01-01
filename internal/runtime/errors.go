package runtime

import (
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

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

type RefusalError struct {
	Reason         RefusalReason
	Conversation   string
	HandoffOf      string
	RunID          string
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

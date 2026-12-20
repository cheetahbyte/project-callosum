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
	// RefusedAsk: the side question during RunID was not accepted (Err).
	RefusedAsk RefusalReason = "ask"
	// RefusedEarlierRun: earlier run RunID of Conversation is unusable
	// (Detail).
	RefusedEarlierRun RefusalReason = "earlier_run"
	// RefusedContext: the context would exceed the limit (Limit), with
	// GuidanceBytes of project guidance. Conversation is empty for a new one.
	RefusedContext RefusalReason = "context"
	// RefusedRecord: the context of Conversation cannot be rebuilt (Detail).
	RefusedRecord RefusalReason = "record"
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

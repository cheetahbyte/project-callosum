package inference

import (
	"fmt"
	"time"
)

// Config selects the Soma target. The caller supplies every field; nothing is
// read from the environment or disk.
type Config struct {
	Endpoint      string
	Token         string
	Identity      *Identity
	Upstream      string
	Model         string
	ContextWindow int
	// Effort is the reasoning effort sent with every model request of the
	// run: one of Efforts, or "" to send none and leave the upstream's
	// default. Soma maps an effort a model does not support to another one
	// without saying so; call CheckEffort first to refuse it instead.
	Effort string
	Budget Budget
	// Activity opts the run's observer in to EventActivity: private, redacted
	// previews of commands, paths and live output. Set it only for the client
	// that started the run. It is not part of the Soma target.
	Activity bool
	// ParallelWorkspaceReads allows list, read, find and grep in a code
	// batch to overlap. Set only when the workspace handler permits that.
	ParallelWorkspaceReads bool
}

type Budget struct {
	MaxRequests int
	MaxCalls    int
}

func (b Budget) requestsExhausted(n int) bool {
	return b.MaxRequests > 0 && n >= b.MaxRequests
}

func (b Budget) resolve() (Budget, error) {
	if b.MaxRequests < 0 || b.MaxCalls < 0 {
		return Budget{}, &InputError{Field: "budget", Message: "the request and tool-call limits must not be negative"}
	}
	return b, nil
}

// Observer receives progress in order. Calls are serialized and made from the
// goroutine running Run or a Soma client goroutine; an observer must not block
// for long. A nil Observer is allowed.
type Observer func(Event)

type EventKind string

const (
	EventStarted    EventKind = "started"
	EventState      EventKind = "state"
	EventText       EventKind = "text"
	EventRequest    EventKind = "request"
	EventTool       EventKind = "tool"
	EventSteering   EventKind = "steering"
	EventDelegation EventKind = "delegation"
	EventContext    EventKind = "context"
	// EventActivity is sent only with Config.Activity, with Event.Activity
	// set. Never log or store it.
	EventActivity EventKind = "activity"
)

type Event struct {
	Kind     EventKind
	Run      RunInfo
	State    State
	Text     string
	Request  RequestInfo
	Tool     ToolInfo
	Steering SteeringInfo

	Delegation DelegationInfo

	Context ContextInfo

	Activity *Activity
}

type DelegationPhase string

const (
	DelegationDelivered  DelegationPhase = "delivered"
	DelegationSuperseded DelegationPhase = "superseded"
	DelegationYielded    DelegationPhase = "yielded"
)

// DelegationInfo is safe metadata about delegated work. Briefs and results
// never appear in it.
type DelegationInfo struct {
	Phase       DelegationPhase
	ChildRunID  string
	RequestID   string
	Superseded  bool
	Outstanding int
}

type SteeringPhase string

const (
	SteeringDelivered      SteeringPhase = "delivered"
	SteeringCallNotStarted SteeringPhase = "call_not_started"
	SteeringSuperseded     SteeringPhase = "superseded"
)

// SteeringInfo is safe metadata about steering. Its text never appears.
type SteeringInfo struct {
	Phase     SteeringPhase
	ID        string
	RequestID string
	Position  int
	Tool      string
}

type RequestInfo struct {
	RequestID string
	Number    int // 1-based
}

type ToolPhase string

// Tool operation phases. Every operation has one ToolStarted and one
// ToolFinished event. A call dispatched to the handler (not a refused,
// cancelled-before-dispatch or delegation call) that is still running
// also has a ToolRunning event at a fixed interval (30 s), driven by a
// timer and never after its ToolFinished. ToolRunning does not count as a
// call, does not change the run state and is not recorded. A rejected
// call was not dispatched.
const (
	ToolStarted  ToolPhase = "started"
	ToolRunning  ToolPhase = "running"
	ToolFinished ToolPhase = "finished"
)

type ToolOutcome string

const (
	ToolOK        ToolOutcome = "ok"
	ToolError     ToolOutcome = "error"
	ToolRejected  ToolOutcome = "rejected"
	ToolCancelled ToolOutcome = "cancelled"
)

// ToolInfo is safe metadata about one tool operation. Arguments, results,
// handler errors and model call IDs never appear in it.
type ToolInfo struct {
	OperationID string
	ParentID    string
	RequestID   string
	Name        string
	Phase       ToolPhase
	Outcome     ToolOutcome   // ToolFinished only
	Truncated   bool          // ToolFinished only: the model saw a capped result, or a search a budget stopped early
	Elapsed     time.Duration // ToolRunning and ToolFinished: time since the operation started
	ChangedPath string
	// ShellStatus is set only on a ToolFinished event for shell or computer_shell whose
	// handler reported a valid result: "exited", "timeout", "cancelled" or
	// "launch_failed". ExitCode is set only when it is "exited". Commands
	// and their output never appear here.
	ShellStatus string
	ExitCode    *int
	// MCPStatus is the bounded report status of a dispatched MCP operation.
	// MCPTool is set only for a server-listed tool with a plain name.
	MCPStatus    string
	MCPTool      string
	RemoteStatus string
}

type State string

const (
	StateRequesting  State = "requesting"
	StateWaiting     State = "waiting"
	StateStreaming   State = "streaming"
	StateStopping    State = "stopping"
	StateRunningTool State = "running_tool"
	StateIdle        State = "idle"
)

type Initiator string

const InitiatorUser Initiator = "user"

type RunInfo struct {
	RunID     string
	RequestID string
	Initiator Initiator
	Upstream  string
	Model     string
}

type Outcome string

const (
	OutcomeCompleted  Outcome = "completed"
	OutcomeIncomplete Outcome = "incomplete"
	OutcomeCancelled  Outcome = "cancelled"
	OutcomeFailed     Outcome = "failed"
)

type UpstreamOutcome string

const (
	// UpstreamNotDispatched means no request reached an upstream (cancelled
	// before submission, or Soma itself rejected the request).
	UpstreamNotDispatched UpstreamOutcome = "not_dispatched"
	UpstreamReported      UpstreamOutcome = "reported"
	// UpstreamUnknown means the request may have been dispatched, but no final
	// reply arrived; upstream work and charges are unknown.
	UpstreamUnknown UpstreamOutcome = "unknown"
)

type Result struct {
	RunInfo
	Outcome Outcome
	Text    string
	// CommentaryEnds indexes the ends of earlier visible replies in Text (UTF-8 bytes).
	CommentaryEnds []int `json:"-"`
	// FinalReply is the exact terminal reply of a completed run, without
	// earlier streamed text or tool-use replies.
	FinalReply string `json:"-"`
	// Unstreamed is the suffix of Text that was not delivered as EventText
	// (for example a final reply sent without text deltas). Show it to
	// avoid printing streamed text twice.
	Unstreamed string
	Partial    bool

	FinishReason    string
	Upstream        UpstreamOutcome
	Elapsed         time.Duration
	TimeToFirstText *time.Duration
	// Usage is the provider-reported usage summed over requests; nil when
	// none was reported (unknown, not zero).
	Usage        *Usage
	UsagePartial bool
	// Requests is the number of model requests started (agent runs, and
	// text runs that steering made send more than one).
	Requests    int
	ToolCalls   int
	NestedCalls int

	Failure *Failure
}

// Usage holds provider-reported token counts. An explicit zero is a reported
// zero. Cost is not reported: Soma reports zero when it has no prices.
type Usage struct {
	Input      int // uncached input tokens
	Output     int
	CacheRead  int
	CacheWrite int
}

// CacheHitPercent is the share of input read from the cache, using Soma's
// denominator (uncached input + cache reads + cache writes), rounded down.
// ok is false when no input was reported.
func (u Usage) CacheHitPercent() (percent int, ok bool) {
	total := u.Input + u.CacheRead + u.CacheWrite
	if total <= 0 {
		return 0, false
	}
	return u.CacheRead * 100 / total, true
}

type FailureCategory string

const (
	FailAuth            FailureCategory = "auth"
	FailNotFound        FailureCategory = "not_found"
	FailRejected        FailureCategory = "rejected"
	FailProtocol        FailureCategory = "protocol"
	FailRateLimit       FailureCategory = "rate_limit"
	FailQuota           FailureCategory = "quota"
	FailContextOverflow FailureCategory = "context_overflow"
	FailUnavailable     FailureCategory = "unavailable"
	FailTransport       FailureCategory = "transport"
	FailTimeout         FailureCategory = "timeout"
	FailToolCall        FailureCategory = "tool_call"
	FailLimit           FailureCategory = "limit"
	FailProvider        FailureCategory = "provider"
	FailStore           FailureCategory = "store"
)

// Failure is a safe description of a failed run.
//
// Failure is result data (Result.Failure), never returned as an error;
// Error only formats it for display, so the XxxError name does not fit.
type Failure struct { //nolint:errname // result data, not a returned error; see above
	Category FailureCategory
	Status   int
	Message  string
}

func (f *Failure) Error() string {
	if f.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d): %s", f.Category, f.Status, f.Message)
	}
	return fmt.Sprintf("%s: %s", f.Category, f.Message)
}

type LimitError struct {
	Size, Limit int
	// Masked is the number of tool results Size already counts as masked
	// beyond those masked before: masking them was not enough.
	Masked int
}

func (e *LimitError) Error() string {
	masked := ""
	if e.Masked > 0 {
		masked = fmt.Sprintf(" even with %d more tool results masked", e.Masked)
	}
	return fmt.Sprintf("the conversation context is %d bytes%s, over the context limit of %d bytes; start a new conversation", e.Size, masked, e.Limit)
}

type InputError struct {
	Field   string
	Message string
}

func (e *InputError) Error() string { return e.Message }

// Package inference runs one headless model inference through a Soma
// gateway and reports its progress and outcome in provider-neutral terms.
//
// Run sends one text-only request. RunEphemeral with a tool handler is an
// agent run: it offers the model the workspace tools list, read, find,
// grep, write, edit and shell (unrestricted native execution as the OS
// user) and loops until the model answers. It can send the workspace's
// project guidance, labeled untrusted, in every request's system prompt;
// Durable.Guidance does the same for a durable run. Without a handler it is
// a text-only run that offers no tools:
//
//	res, err := inference.Run(ctx, cfg, prompt, observer)
//	res, err := inference.RunEphemeral(ctx, cfg, prompt, observer, inference.Tools{
//		Call: call, Guidance: text,
//	})
//
// Config.Effort sets the reasoning effort of every model request of a run.
// CheckEffort verifies it against Soma's model catalog first, because Soma
// replaces or drops an unsupported effort without saying so:
//
//	cfg.Effort = "high"
//	err := inference.CheckEffort(ctx, cfg)
//
// Tools.Skills and Durable.Skills add skills the user selected, labeled
// untrusted, after the guidance; they change no tools and need an agent run.
//
// RunConversation sends a text-only follow-up after the earlier turns of a
// conversation, under a run ID the caller supplies; Validate and
// CheckContext check its input before the caller admits the request:
//
//	err := inference.Validate(ctx, cfg, prompt)
//	err = inference.CheckContext(limit, prior, prompt)
//	res, err := inference.RunConversation(ctx, cfg, runID, prior, prompt, observer)
//
// RunDurable is the durable run: it sends the earlier turns and the prompt
// under a caller-supplied run ID, offers the workspace tools when it has a
// tool handler, and records each model request and tool operation through a
// Recorder before dispatch and after it settles. A recorder error stops the
// run before the next dispatch with FailStore:
//
//	res, err := inference.RunDurable(ctx, cfg, prompt, observer, inference.Durable{
//		RunID: runID, Prior: prior, Call: call, Recorder: rec,
//	})
//
// A durable run with an Inbox takes the user's steering and its delegated
// children's results at safe boundaries: it delivers them in its next
// request, starts no call while steering is pending and completes with no
// reply while either is pending. A durable agent run with a Delegation that
// can delegate also offers delegate and delegation_result, and yields
// without model requests while its children are outstanding.
//
// Every agent run also offers code: a Starlark script that calls list, read,
// find and grep through a tools module and returns only what it prints.
// Nothing turns it off. The script runs in an interpreter process of its
// own with bounded steps, computing time, memory and output. Each call it
// makes is validated, reported (ToolInfo.ParentID) and recorded
// (OperationIntent.Parent) like a call of a reply, and charged to a
// nested-call limit of the run (Result.NestedCalls).
//
// Agent runs are trusted with every tool; Callosum asks for no grant or approval.
// File tools take workspace-relative paths by contract, so a list, read,
// find, grep, write or edit call whose path is absolute or leaves the
// workspace lexically has invalid arguments. Such calls, unknown tools and
// other invalid arguments are rejected without reaching the handler.
//
// err is non-nil only when the request was rejected before a run started
// (empty prompt, incomplete or invalid configuration);
// it is an *InputError whose message is safe to show. Otherwise the run
// started and res.Outcome holds its single terminal outcome. Failure messages
// are written by this package; raw provider errors, credentials and prompts
// never appear in results, events or diagnostics.
package inference

import (
	"fmt"
	"time"
)

// Config selects the Soma target. The caller supplies every field; nothing is
// read from the environment or disk.
type Config struct {
	// Endpoint is the Soma server base URL. HTTPS is required except for
	// loopback hosts (localhost, 127.0.0.0/8, ::1).
	Endpoint string
	// Token is the Soma bearer token. It is sent only to Endpoint.
	Token string
	// Identity replaces Token with a key registered at Soma. Exactly one
	// of Token and Identity is set.
	Identity *Identity
	// Upstream names the upstream configured on the Soma server.
	Upstream string
	// Model is the upstream model ID.
	Model string
	// Effort is the reasoning effort sent with every model request of the
	// run: one of Efforts, or "" to send none and leave the upstream's
	// default. Soma maps an effort a model does not support to another one
	// without saying so; call CheckEffort first to refuse it instead.
	Effort string
	// Budget bounds an agent run: RunEphemeral or RunDurable with a tool
	// handler. It is not part of the Soma target, and
	// text-only runs ignore it. The zero value imposes no count limits.
	Budget Budget
	// Activity opts the run's observer in to EventActivity: private, redacted
	// previews of commands, paths and live output. Set it only for the client
	// that started the run. It is not part of the Soma target.
	Activity bool
	// ParallelWorkspaceReads allows list, read, find and grep in a code
	// batch to overlap. Set only when the workspace handler permits that.
	ParallelWorkspaceReads bool
}

// Budget bounds one agent run. A zero field means no count limit; a negative field is an
// *InputError ("budget") before the run starts.
type Budget struct {
	// MaxRequests bounds the logical model requests of the run.
	MaxRequests int
	// MaxCalls bounds the tool calls of the run in total.
	MaxCalls int
}

func (b Budget) requestsExhausted(n int) bool {
	return b.MaxRequests > 0 && n >= b.MaxRequests
}

// resolve returns the effective budget, or an *InputError when a field is
// negative.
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

// EventKind identifies an Event.
type EventKind string

const (
	// EventStarted is sent once, before any request, with Event.Run set.
	EventStarted EventKind = "started"
	// EventState reports a progress state change in Event.State.
	EventState EventKind = "state"
	// EventText carries one visible answer-text fragment in Event.Text.
	// Fragments arrive in order; reasoning, tool and keepalive payloads are
	// never sent as text.
	EventText EventKind = "text"
	// EventRequest is sent by agent runs before each logical model
	// request, with Event.Request set. Run does not send it.
	EventRequest EventKind = "request"
	// EventTool is sent by agent runs when a tool operation starts, at a
	// fixed interval while a dispatched call is running, and when it
	// finishes, with Event.Tool set.
	EventTool EventKind = "tool"
	// EventSteering is sent by durable runs when steering is delivered or
	// stops a stale call or reply, with Event.Steering set.
	EventSteering EventKind = "steering"
	// EventDelegation is sent by durable runs when a delegated result is
	// delivered or stops a stale reply, or when the run yields to wait for
	// its children, with Event.Delegation set.
	EventDelegation EventKind = "delegation"
	// EventContext is sent by durable runs when a request is the first to
	// send tool results masked, with Event.Context set.
	EventContext EventKind = "context"
	// EventActivity is sent only with Config.Activity, with Event.Activity
	// set. Never log or store it.
	EventActivity EventKind = "activity"
)

// Event is one progress observation.
type Event struct {
	Kind     EventKind
	Run      RunInfo      // EventStarted
	State    State        // EventState
	Text     string       // EventText
	Request  RequestInfo  // EventRequest
	Tool     ToolInfo     // EventTool
	Steering SteeringInfo // EventSteering
	// Delegation is set for EventDelegation.
	Delegation DelegationInfo
	// Context is set for EventContext.
	Context ContextInfo
	// Activity is set for EventActivity.
	Activity *Activity
}

// DelegationPhase says what happened with delegated work.
type DelegationPhase string

// Delegation phases.
const (
	// DelegationDelivered: the result of child run ChildRunID was sent in
	// request RequestID; Superseded says it was flagged as superseded.
	DelegationDelivered DelegationPhase = "delivered"
	// DelegationSuperseded: a final reply did not complete the run because
	// a delegated result was pending; its text is not part of the answer,
	// and another request delivers the result.
	DelegationSuperseded DelegationPhase = "superseded"
	// DelegationYielded: a final reply left Outstanding direct children
	// unsettled, so the run yields (StateIdle follows) until a result may
	// be pending. Its text stays part of the answer.
	DelegationYielded DelegationPhase = "yielded"
)

// DelegationInfo is safe metadata about delegated work. Briefs and results
// never appear in it.
type DelegationInfo struct {
	Phase       DelegationPhase
	ChildRunID  string // DelegationDelivered
	RequestID   string // DelegationDelivered
	Superseded  bool   // DelegationDelivered
	Outstanding int    // DelegationYielded
}

// SteeringPhase says what pending steering did.
type SteeringPhase string

// Steering phases.
const (
	// SteeringDelivered: steering ID was sent in request RequestID.
	SteeringDelivered SteeringPhase = "delivered"
	// SteeringCallNotStarted: the call at Position for Tool was not
	// started because steering was pending.
	SteeringCallNotStarted SteeringPhase = "call_not_started"
	// SteeringSuperseded: a final reply did not complete the run because
	// steering was pending; another request delivers it.
	SteeringSuperseded SteeringPhase = "superseded"
)

// SteeringInfo is safe metadata about steering. Its text never appears.
type SteeringInfo struct {
	Phase     SteeringPhase
	ID        string // SteeringDelivered
	RequestID string // SteeringDelivered
	Position  int    // SteeringCallNotStarted
	Tool      string // SteeringCallNotStarted
}

// RequestInfo identifies one logical model request of a run.
type RequestInfo struct {
	RequestID string
	Number    int // 1-based
}

// ToolPhase says whether a tool operation started, is still running or
// finished.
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

// ToolOutcome is the result of a finished tool operation.
type ToolOutcome string

// Tool operation outcomes.
const (
	ToolOK        ToolOutcome = "ok"
	ToolError     ToolOutcome = "error"     // the handler returned an error
	ToolRejected  ToolOutcome = "rejected"  // unknown tool or invalid arguments, including a file-tool path outside the workspace; not dispatched
	ToolCancelled ToolOutcome = "cancelled" // the run was cancelled before or while the handler ran
)

// ToolInfo is safe metadata about one tool operation. Arguments, results,
// handler errors and model call IDs never appear in it.
type ToolInfo struct {
	OperationID string
	// ParentID is set for a call a code script made: the operation ID of
	// that code call. Such calls count in Result.NestedCalls.
	ParentID  string
	RequestID string // the request whose reply asked for the call
	Name      string // offered tool name or "unknown"
	Phase     ToolPhase
	Outcome   ToolOutcome   // ToolFinished only
	Truncated bool          // ToolFinished only: the model saw a capped result, or a search a budget stopped early
	Elapsed   time.Duration // ToolRunning and ToolFinished: time since the operation started
	// ChangedPath is set only on a ToolFinished event with ToolOK for write
	// or edit, and for a confirmed computer_edit: the cleaned, slash-separated
	// path relative to the workspace of that tool.
	ChangedPath string
	// ShellStatus is set only on a ToolFinished event for shell or computer_shell whose
	// handler reported a valid result: "exited", "timeout", "cancelled" or
	// "launch_failed". ExitCode is set only when it is "exited". Commands
	// and their output never appear here.
	ShellStatus string
	ExitCode    *int
	// MCPStatus is the bounded report status of a dispatched MCP operation.
	// MCPTool is set only for a server-listed tool with a plain name.
	MCPStatus string
	MCPTool   string
	// RemoteStatus is the status a dispatched computer operation settled
	// with: ok, failed, denied, disconnected, interrupted or cancelled.
	RemoteStatus string
}

// State is the live progress of a started run.
type State string

const (
	// StateRequesting means the request is being submitted to Soma.
	StateRequesting State = "requesting"
	// StateWaiting means Soma is restarting (draining); the request will be
	// submitted once it is ready again.
	StateWaiting State = "waiting"
	// StateStreaming means Soma accepted the request and output is arriving.
	StateStreaming State = "streaming"
	// StateStopping means cancellation or the deadline was accepted; Soma was
	// asked to abort and the run is settling (bounded).
	StateStopping State = "stopping"
	// StateRunningTool means a tool operation is running (agent runs only).
	StateRunningTool State = "running_tool"
	// StateIdle means the run yielded while its delegated children are
	// outstanding; it sends no request until a result may be pending.
	StateIdle State = "idle"
)

// Initiator records what started a run. M1 runs are always user-initiated.
type Initiator string

// InitiatorUser marks a run started by the user.
const InitiatorUser Initiator = "user"

// RunInfo correlates a run and its first model request.
type RunInfo struct {
	RunID     string
	RequestID string
	Initiator Initiator
	Upstream  string
	Model     string
}

// Outcome is the single terminal outcome of a started run.
type Outcome string

// Run outcomes.
const (
	OutcomeCompleted  Outcome = "completed"
	OutcomeIncomplete Outcome = "incomplete" // stopped at the output limit
	OutcomeCancelled  Outcome = "cancelled"
	OutcomeFailed     Outcome = "failed"
)

// UpstreamOutcome says what is known about upstream work for the request.
type UpstreamOutcome string

const (
	// UpstreamNotDispatched means no request reached an upstream (cancelled
	// before submission, or Soma itself rejected the request).
	UpstreamNotDispatched UpstreamOutcome = "not_dispatched"
	// UpstreamReported means Soma returned a final reply for the request.
	UpstreamReported UpstreamOutcome = "reported"
	// UpstreamUnknown means the request may have been dispatched, but no final
	// reply arrived; upstream work and charges are unknown.
	UpstreamUnknown UpstreamOutcome = "unknown"
)

// Result is the terminal report of a started run.
type Result struct {
	RunInfo
	Outcome Outcome
	// Text is all answer text known for the run: the streamed fragments,
	// or the final reply's text when that extends them. It is partial
	// unless Outcome is OutcomeCompleted. It omits a final reply that a
	// pending delegated result made stale (DelegationSuperseded).
	Text string
	// CommentaryEnds indexes the ends of earlier visible replies in Text (UTF-8 bytes).
	CommentaryEnds []int `json:"-"`
	// FinalReply is the exact terminal reply of a completed run, without
	// earlier streamed text or tool-use replies.
	FinalReply string `json:"-"`
	// Unstreamed is the suffix of Text that was not delivered as EventText
	// (for example a final reply sent without text deltas). Show it to
	// avoid printing streamed text twice.
	Unstreamed string
	// Partial is true when some text exists but the outcome is not
	// OutcomeCompleted.
	Partial bool
	// FinishReason is the provider-supplied finish reason, if any.
	FinishReason string
	Upstream     UpstreamOutcome
	// Elapsed runs from the start of the request to the terminal outcome.
	Elapsed time.Duration
	// TimeToFirstText runs from the start of the request to the first
	// visible text fragment; nil when no fragment arrived.
	TimeToFirstText *time.Duration
	// Usage is the provider-reported usage summed over requests; nil when
	// none was reported (unknown, not zero).
	Usage *Usage
	// UsagePartial is true when Usage omits requests that reported none.
	UsagePartial bool
	// Requests is the number of model requests started (agent runs, and
	// text runs that steering made send more than one).
	Requests int
	// ToolCalls is the number of tool calls handled, dispatched or
	// rejected (agent runs).
	ToolCalls int
	// NestedCalls is the number of tool calls made by code scripts,
	// dispatched or rejected. They are not part of ToolCalls and have
	// their own limit.
	NestedCalls int
	// Failure is set when Outcome is OutcomeFailed.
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

// FailureCategory is a stable, safe failure code.
type FailureCategory string

// Failure categories.
const (
	FailAuth            FailureCategory = "auth"             // credential rejected
	FailNotFound        FailureCategory = "not_found"        // unknown upstream or model
	FailRejected        FailureCategory = "rejected"         // request refused as invalid
	FailProtocol        FailureCategory = "protocol"         // incompatible Soma protocol or not a Soma server
	FailRateLimit       FailureCategory = "rate_limit"       // rate limited
	FailQuota           FailureCategory = "quota"            // quota exhausted
	FailContextOverflow FailureCategory = "context_overflow" // prompt exceeds the context window
	FailUnavailable     FailureCategory = "unavailable"      // Soma, gateway or upstream unavailable
	FailTransport       FailureCategory = "transport"        // connection failed, or a broken, malformed or stalled stream
	FailTimeout         FailureCategory = "timeout"          // the context deadline passed
	FailToolCall        FailureCategory = "tool_call"        // an unsupported or malformed tool call
	FailLimit           FailureCategory = "limit"            // a request or tool-call limit was reached
	FailProvider        FailureCategory = "provider"         // any other provider failure
	FailStore           FailureCategory = "store"            // work history could not be saved
)

// Failure is a safe description of a failed run.
//
// Failure is result data (Result.Failure), never returned as an error;
// Error only formats it for display, so the XxxError name does not fit.
type Failure struct { //nolint:errname // result data, not a returned error; see above
	Category FailureCategory
	// Status is the HTTP status reported for the failure, or 0.
	Status int
	// Message is a short, safe, actionable summary written by this package.
	Message string
}

func (f *Failure) Error() string {
	if f.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d): %s", f.Category, f.Status, f.Message)
	}
	return fmt.Sprintf("%s: %s", f.Category, f.Message)
}

// LimitError reports a rebuilt conversation context larger than its limit,
// in bytes. Its message is the FailLimit message a run would report.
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

// InputError reports a request rejected before a run started. Field names
// the offending input ("prompt", "endpoint", "token", "upstream", "model",
// "tools", "run", "history", "context", "budget", "guidance"); Message is
// safe to show.
type InputError struct {
	Field   string
	Message string
}

func (e *InputError) Error() string { return e.Message }

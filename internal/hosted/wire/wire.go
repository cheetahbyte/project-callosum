// Package wire is the contract between a hosted runtime and its local
// clients: HTTP/1.1 with JSON over a private Unix domain socket.
//
//	GET  /v1/host                                    -> HostInfo
//	GET  /v1/runs                                    -> RunsResponse: the host's active runs
//	POST /v1/runs                      StartRequest  -> StartResponse (201 new, 200 duplicate)
//	GET  /v1/runs/{id}                               -> Snapshot
//	POST /v1/runs/{id}/cancel                        -> Snapshot (idempotent)
//	POST /v1/runs/{id}/steer           SteerRequest  -> SteerResponse (idempotent per request ID)
//	GET  /v1/runs/{id}/events[?after=N]              -> stream of Frame, one JSON object per line
//
// Any other status carries an ErrorResponse. Messages are safe to show. An
// unknown path or method is 404 with CodeInvalidRequest. A cancel reply
// reports StatusStopping, or StatusEnded when the run settled first.
//
// # Observing
//
// Every event of a run has a cursor: 1 for its first event, increasing by
// one. The events stream sends frames in cursor order and ends after the
// frame that reports the end of the run: an EventOutcome event, or a
// snapshot whose Status is StatusEnded. A stream that closes earlier was
// disconnected; reconnect with after set to the cursor of the last frame
// received.
//
//   - With after=N the stream replays events N+1.. when the host still
//     retains them, then continues live.
//   - Without after, or when N is outside the retained window, the first
//     frame is a snapshot instead. A snapshot replaces everything the client
//     knows about the run up to its cursor: discard accumulated text and
//     adopt the snapshot's.
//
// # Hosts and restarts
//
// A host is in-memory or durable (HostInfo.Durable). An in-memory host
// holds run state in its memory only: after a restart every earlier run ID
// and cursor is unknown (CodeUnknownRun) and a resent request ID starts a
// new run.
//
// A durable host runs agent work of the shared runtime in one workspace
// (HostInfo.Workspace) and saves it in the work history. Events and cursors
// are still held in memory only, but its runs outlive it:
//
//   - A run the host does not hold in memory, such as one from before a
//     restart, is reported from the work history (Snapshot.Saved): its
//     snapshot has cursor 0, and its events stream is that snapshot alone,
//     whatever after was. Nothing is replayed and no model is contacted.
//   - Resending a request ID the history accepted reports that run
//     (Duplicate) and starts nothing; changing the prompt, conversation,
//     pin or model selection is CodeRequestConflict.
//   - A run whose owner died before it ended is recorded as "interrupted",
//     or "stopped" when its cancellation had been accepted, and reported
//     ended with that outcome. It is never resumed or retried.
//   - A run that is live in another process is reported active with
//     Snapshot.NotOwned set; the host never takes it over, and refuses to
//     stream or cancel it (CodeNotOwner).
//
// Only top-level runs of the host's workspace and of its assistants' main
// chats (see assistants.go) are served; side questions,
// follow-ups and delegated runs are CodeUnknownRun.
//
// # Conversations and steering
//
// On a durable host a start may continue a saved conversation of its
// workspace (StartRequest.ConversationID) as its next agent run. While the
// conversation's latest run is still live the start is refused with
// CodeConversationBusy, never turned into a follow-up: steer the live run
// instead, or start again once it ended. Steering records a message the
// live run applies before its next model request; the run's events report
// it (EventSteering) without its text. An in-memory host has no
// conversations (CodeInvalidRequest) and takes no steering
// (CodeNotSteerable).
//
// Run routes carry no credential, endpoint or prompt back to a client.
// The socket-only operator API is documented separately in access.go.
package wire

import "time"

// Content types.
const (
	ContentJSON   = "application/json"
	ContentStream = "application/x-ndjson"
	ContentUpload = "multipart/form-data"
	ContentBytes  = "application/octet-stream"
)

// StartRequest asks the host to start one run.
type StartRequest struct {
	// RequestID deduplicates a resend: the same ID, prompt, conversation,
	// pin, model and skill selection report the run already started. It
	// is required: at most 128 bytes of printable ASCII without spaces.
	RequestID string `json:"request_id"`
	Prompt    string `json:"prompt"`
	// Upstream, Model and Effort optionally select the model for this turn
	// on a durable host. They never select an endpoint or credential.
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// Skill optionally names one skill for a local durable start.
	Skill string `json:"skill,omitempty"`
	// The following options are only available for ordinary local durable runs,
	// except that a paired client may set Machine to local or an exact
	// COMPUTER/WORKSPACE from GET /v1/session-machines, never to a role.
	Name            string   `json:"name,omitempty"`
	Worktree        bool     `json:"worktree,omitempty"`
	Revision        string   `json:"revision,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	Machine         string   `json:"machine,omitempty"`
	Skills          []string `json:"skills,omitempty"`
	MaxRequests     int      `json:"max_requests,omitempty"`
	MaxCalls        int      `json:"max_calls,omitempty"`
	Retain          bool     `json:"retain,omitempty"`
	MaxContextBytes int      `json:"max_context_bytes,omitempty"`
	MCPServerFile   string   `json:"mcp_server_file,omitempty"`
	AskDuring       string   `json:"ask_during,omitempty"`
	FollowUpDuring  string   `json:"follow_up_during,omitempty"`
	HandoffOf       string   `json:"handoff_of,omitempty"`
	// An omitted NextTurn preserves hosted continuation's next-turn-only behavior.
	NextTurn *bool `json:"next_turn,omitempty"`
	// Questions lets the run ask its user and wait (see threads.go). A side
	// question or follow-up takes none.
	Questions bool `json:"questions,omitempty"`

	// Attachments are absolute paths on the host of files to send with the
	// prompt, for a local durable start.
	Attachments []string `json:"attachments,omitempty"`
	// TimeoutMS bounds the run; 0 selects the host's default. Values over
	// the host's maximum are rejected.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
	// Workspace, when set, is the absolute workspace the client expects
	// the run to work in. A host serving another workspace, or none,
	// refuses the start with CodeWorkspaceMismatch; nothing is recorded or
	// sent.
	Workspace string `json:"workspace,omitempty"`
	// ConversationID, when set, continues that saved conversation of a
	// durable host's workspace. It is part of the request a RequestID
	// names: a resend with another conversation is CodeRequestConflict.
	ConversationID string `json:"conversation_id,omitempty"`
	// ExpectedRunID pins a continuation to the last run of this conversation.
	ExpectedRunID string `json:"expected_run_id,omitempty"`
}

// AgentTurnRequest starts a turn as the selected project agent on the local
// socket. The conversation must already be the agent's responsibility.
type AgentTurnRequest struct {
	StartRequest
	ProjectID   string `json:"project_id"`
	AssistantID string `json:"assistant_id"`
}

// RunsResponse lists the runs a host holds that have not ended: active or
// stopping, oldest first. Runs live in another process are not listed.
type RunsResponse struct {
	Runs []Snapshot `json:"runs"`
}

// SteerRequest steers a live run of a durable host.
type SteerRequest struct {
	// RequestID deduplicates a resend: the same ID with the same message
	// reports the steering already recorded. Same rules as
	// StartRequest.RequestID.
	RequestID string `json:"request_id"`
	// Message is the steering text, at most 16 KiB of UTF-8. It is never
	// sent back.
	Message string `json:"message"`
}

// SteerResponse reports recorded steering.
type SteerResponse struct {
	SteeringID string `json:"steering_id"`
	// Duplicate is true when RequestID named steering already recorded.
	Duplicate bool `json:"duplicate,omitempty"`
	// State is "pending", "delivered" or "undelivered".
	State string `json:"state"`
}

// HostInfo identifies the host serving the socket.
type HostInfo struct {
	ManualRestart bool   `json:"manual_restart,omitempty"`
	Version       string `json:"version,omitempty"`
	Revision      string `json:"revision,omitempty"`
	UpdatePending bool   `json:"update_pending,omitempty"`
	// InstanceID is random for each start of a host; a client that sees it
	// change knows the host restarted.
	InstanceID string    `json:"instance_id"`
	PID        int       `json:"pid"`
	StartedAt  time.Time `json:"started_at"`
	// Durable reports a host whose runs are saved in the work history (see
	// the package documentation).
	Durable bool `json:"durable"`
	// Workspace is the canonical absolute workspace of a durable host: free
	// of symlinks. It is empty for an in-memory host.
	Workspace string `json:"workspace,omitempty"`
	// Attachments reports a host that takes files with an assistant chat
	// message. Without it, a client must not send a message that has some.
	Attachments bool `json:"attachments,omitempty"`
	// Skills reports a host that takes a skill with an assistant chat
	// message. Without it, a client must not send a message that names one.
	Skills bool `json:"skills,omitempty"`
	// Questions reports a host that serves the routes of threads.go and takes
	// AssistantChatRequest.Questions.
	Questions bool `json:"questions,omitempty"`
	// MCPDefinitions reports a host that takes MCP definitions with a URL or
	// a command that is not an absolute path.
	MCPDefinitions bool `json:"mcp_definitions,omitempty"`
}

// StartResponse reports the run a StartRequest refers to.
type StartResponse struct {
	Run Snapshot `json:"run"`
	// Duplicate is true when RequestID named a run that already existed.
	Duplicate bool `json:"duplicate,omitempty"`
}

// Status is the lifecycle of a hosted run.
type Status string

// Run statuses.
const (
	StatusActive   Status = "active"
	StatusStopping Status = "stopping" // cancellation accepted, not yet settled
	StatusEnded    Status = "ended"    // Result is set
)

// Snapshot is the current state of a run, complete up to Cursor.
type Snapshot struct {
	// Diagnostics are recent local-only runtime notices.
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	RunID       string       `json:"run_id"`
	// Workspace is the actual checkout for an ordinary local durable run.
	Workspace string `json:"workspace,omitempty"`
	// OwnerWorkspace names the checkout whose socket serves this run.
	OwnerWorkspace string `json:"owner_workspace,omitempty"`
	SideOf         string `json:"side_of,omitempty"`
	SideKind       string `json:"side_kind,omitempty"`
	// Accepted-turn metadata is available on the local socket only.
	HandoffOf    string `json:"handoff_of,omitempty"`
	RecordBytes  int    `json:"record_bytes,omitempty"`
	SwitchedFrom string `json:"switched_from,omitempty"`
	FollowsRunID string `json:"follows_run_id,omitempty"`
	// ConversationID is the saved conversation of a durable host's run.
	ConversationID string `json:"conversation_id,omitempty"`
	// Saved reports a snapshot read from the work history rather than the
	// host's memory: there are no events to replay. Text is the saved
	// answer, and Result holds only Outcome and ElapsedMS.
	Saved bool `json:"saved,omitempty"`
	// NotOwned reports a run that is live in another process: this host
	// cannot stream or cancel it (CodeNotOwner).
	NotOwned bool `json:"not_owned,omitempty"`
	// Cursor is the cursor of the last event this snapshot includes.
	Cursor   uint64 `json:"cursor"`
	Status   Status `json:"status"`
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	// State is the latest progress state (see the inference package):
	// "requesting", "waiting", "streaming", "stopping" or "running_tool".
	State string `json:"state,omitempty"`
	// Text is all answer text observed so far.
	Text string `json:"text,omitempty"`
	// Result is set when Status is StatusEnded.
	Result *Result `json:"result,omitempty"`
}

// EventKind identifies an Event.
type EventKind string

// Event kinds. Their meaning follows the inference package's events.
const (
	EventDiagnostic EventKind = "diagnostic"
	EventStarted    EventKind = "started"
	EventState      EventKind = "state"
	EventText       EventKind = "text"
	EventRequest    EventKind = "request"
	EventTool       EventKind = "tool"
	EventSteering   EventKind = "steering"
	// EventOutcome is the last event of a run, with Result set.
	EventOutcome EventKind = "outcome"
)

// Event is one observation of a run. Only the field for its Kind is set.
type Event struct {
	Diagnostic *Diagnostic `json:"diagnostic,omitempty"`
	Kind       EventKind   `json:"kind"`
	State      string      `json:"state,omitempty"`    // EventState
	Text       string      `json:"text,omitempty"`     // EventText: one answer fragment
	Request    *Request    `json:"request,omitempty"`  // EventRequest
	Tool       *Tool       `json:"tool,omitempty"`     // EventTool
	Steering   *Steering   `json:"steering,omitempty"` // EventSteering
	Result     *Result     `json:"result,omitempty"`   // EventOutcome

	ProjectSession *ProjectSession `json:"project_session,omitempty"` // EventProjectSession
}

// DelegationProgress reports delivery or waiting without exposing a child transcript.
type DelegationProgress struct {
	Phase       string `json:"phase"`
	ChildRunID  string `json:"child_run_id,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
	Superseded  bool   `json:"superseded,omitempty"`
	Outstanding int    `json:"outstanding,omitempty"`
}

// Diagnostic is a local-only runtime notice, never sent to paired clients.
type Diagnostic struct {
	ChildRequest    string              `json:"child_request,omitempty"`
	Delegation      *DelegationProgress `json:"delegation,omitempty"`
	ChildTool       *Tool               `json:"child_tool,omitempty"`
	Settings        *RunSettings        `json:"settings,omitempty"`
	Skill           *ActiveSkill        `json:"skill,omitempty"`
	Context         *ContextMask        `json:"context,omitempty"`
	Result          *Result             `json:"result,omitempty"`
	Activity        *RunActivity        `json:"activity,omitempty"`
	Kind            string              `json:"kind"`
	Message         string              `json:"message,omitempty"`
	RunID           string              `json:"run_id,omitempty"`
	ParentRunID     string              `json:"parent_run_id,omitempty"`
	ConversationID  string              `json:"conversation_id,omitempty"`
	Path            string              `json:"path,omitempty"`
	Name            string              `json:"name,omitempty"`
	Loaded          bool                `json:"loaded,omitempty"`
	Bytes           int64               `json:"bytes,omitempty"`
	SHA256          string              `json:"sha256,omitempty"`
	Reason          string              `json:"reason,omitempty"`
	Outcome         string              `json:"outcome,omitempty"`
	Confirmed       int                 `json:"confirmed,omitempty"`
	Unknown         int                 `json:"unknown,omitempty"`
	NotStarted      int                 `json:"not_started,omitempty"`
	Depth           int                 `json:"depth,omitempty"`
	Requests        int                 `json:"requests,omitempty"`
	AllowDelegation bool                `json:"allow_delegation,omitempty"`
	ParentTerminal  bool                `json:"parent_terminal,omitempty"`
	OperationID     string              `json:"operation_id,omitempty"`
	Tool            string              `json:"tool,omitempty"`
	Outstanding     int                 `json:"outstanding,omitempty"`
	Stopped         int                 `json:"stopped,omitempty"`
	Interrupted     bool                `json:"interrupted,omitempty"`
}

// RunSettings deliberately excludes credentials, endpoints and config paths.
type RunSettings struct {
	EndpointSource string  `json:"endpoint_source,omitempty"`
	Upstream       Setting `json:"upstream"`
	Model          Setting `json:"model"`
	Effort         Setting `json:"effort"`
}

// Setting reports an effective value and its source.
type Setting struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

// ActiveSkill reports the selected skill without its contents.
type ActiveSkill struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// ContextMask counts tool results newly masked in a model request.
type ContextMask struct {
	RequestID    string `json:"request_id"`
	Masked       int    `json:"masked"`
	MaskedBytes  int    `json:"masked_bytes"`
	ContextBytes int    `json:"context_bytes"`
	Limit        int    `json:"limit"`
}

// RunActivity is an in-memory local preview, never saved to work history.
type RunActivity struct {
	Requests     int                `json:"requests"`
	Usage        *Usage             `json:"usage,omitempty"`
	UsagePartial bool               `json:"usage_partial,omitempty"`
	Operation    *OperationActivity `json:"operation,omitempty"`
}

// OperationActivity previews one operation with the runtime’s redaction and bounds.
type OperationActivity struct {
	Tool
	Action           string `json:"action,omitempty"`
	Command          string `json:"command,omitempty"`
	Cwd              string `json:"cwd,omitempty"`
	Path             string `json:"path,omitempty"`
	Stdout           string `json:"stdout,omitempty"`
	Stderr           string `json:"stderr,omitempty"`
	PreviewTruncated bool   `json:"preview_truncated,omitempty"`
}

// Request identifies one logical model request of a run.
type Request struct {
	RequestID string `json:"request_id"`
	Number    int    `json:"number"`
}

// Tool is payload-free metadata about one tool operation. Arguments,
// results and commands never appear.
type Tool struct {
	OperationID string `json:"operation_id"`
	// ParentID is the code operation whose script made this call, if any.
	ParentID    string `json:"parent_id,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
	Name        string `json:"name"`
	Phase       string `json:"phase"` // "started", "running" or "finished"
	Outcome     string `json:"outcome,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
	ElapsedMS   int64  `json:"elapsed_ms,omitempty"`
	ChangedPath string `json:"changed_path,omitempty"`
	ShellStatus string `json:"shell_status,omitempty"`
	MCPStatus   string `json:"mcp_status,omitempty"` // local only
	MCPTool     string `json:"mcp_tool,omitempty"`   // local only
	ExitCode    *int   `json:"exit_code,omitempty"`
}

// Steering is payload-free metadata about steering; its text never appears.
type Steering struct {
	Phase     string `json:"phase"`
	ID        string `json:"id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Position  int    `json:"position,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

// Result is the terminal report of a run. The answer text is the run's
// accumulated text (Snapshot.Text, or the EventText fragments in order).
type Result struct {
	// Outcome is "completed", "incomplete", "cancelled" or "failed"; a
	// saved run whose owner died before it ended is "interrupted", or
	// "stopped" when its cancellation had been accepted.
	Outcome         string   `json:"outcome"`
	Partial         bool     `json:"partial,omitempty"`
	FinishReason    string   `json:"finish_reason,omitempty"`
	UpstreamOutcome string   `json:"upstream_outcome,omitempty"` // "not_dispatched", "reported" or "unknown"
	ElapsedMS       int64    `json:"elapsed_ms"`
	CommentaryEnds  []int    `json:"commentary_ends,omitempty"`
	Usage           *Usage   `json:"usage,omitempty"` // nil when none was reported
	UsagePartial    bool     `json:"usage_partial,omitempty"`
	Requests        int      `json:"requests,omitempty"`
	ToolCalls       int      `json:"tool_calls,omitempty"`
	Failure         *Failure `json:"failure,omitempty"` // set when Outcome is "failed"
}

// Usage holds provider-reported token counts.
type Usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

// Failure is a safe description of a failed run.
type Failure struct {
	Category string `json:"category"`
	Status   int    `json:"status,omitempty"`
	Message  string `json:"message"`
}

// Frame is one line of an events stream. Exactly one of Event and Snapshot
// is set. Cursor is the position to resume after.
type Frame struct {
	Cursor   uint64    `json:"cursor"`
	Event    *Event    `json:"event,omitempty"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

// ErrorCode is a stable error code.
type ErrorCode string

// Error codes with their HTTP status.
const (
	CodeInvalidConfiguration ErrorCode = "invalid_configuration" // Local CLI configuration error, not a run failure.
	CodeInvalidRequest       ErrorCode = "invalid_request"       // 400; 404 for an unknown path or method
	CodeUnknownRun           ErrorCode = "unknown_run"           // 404: never existed, evicted, or from before an in-memory host's restart
	CodeRequestConflict      ErrorCode = "request_conflict"      // 409: request ID reused with a different prompt
	CodeNotOwner             ErrorCode = "not_owner"             // 409: the run is live in another process
	// CodeWorkspaceMismatch is 409: StartRequest.Workspace is not the
	// host's workspace.
	CodeWorkspaceMismatch ErrorCode = "workspace_mismatch"
	// CodeConversationBusy is 409: the conversation's latest run is live.
	CodeConversationBusy ErrorCode = "conversation_busy"
	// CodeNotResponsible is 409: this agent does not hold the conversation.
	CodeNotResponsible ErrorCode = "not_responsible"
	// CodeStaleRevision is 409: the conversation has advanced; nothing was started.
	CodeStaleRevision       ErrorCode = "stale_revision"
	CodeUnknownConversation ErrorCode = "unknown_conversation" // 404
	// CodeNotSteerable is 409: the run takes no steering: it ended, is
	// finishing, or runs on an in-memory host.
	CodeNotSteerable ErrorCode = "not_steerable"
	// CodeBusy is 429: too many active runs, or another agent run or
	// background job is using a durable host's workspace.
	CodeBusy                          ErrorCode = "busy"
	CodeSomaEnrollmentRequiresPairing ErrorCode = "soma_enrollment_requires_pairing" // 403
	CodeSomaEnrollmentUnavailable     ErrorCode = "soma_enrollment_unavailable"      // 409
	CodeShuttingDown                  ErrorCode = "shutting_down"                    // 503
	CodeInternal                      ErrorCode = "internal"                         // 500
)

// Error is a refused request. Message is safe to show.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

// ErrorResponse is the body of every non-2xx response.
type ErrorResponse struct {
	Error Error `json:"error"`
}

package wire

import "time"

const (
	ContentJSON   = "application/json"
	ContentStream = "application/x-ndjson"
	ContentUpload = "multipart/form-data"
	ContentBytes  = "application/octet-stream"
)

type StartRequest struct {
	// RequestID deduplicates a resend: the same ID, prompt, conversation,
	// pin, model and skill selection report the run already started. It
	// is required: at most 128 bytes of printable ASCII without spaces.
	RequestID string `json:"request_id"`
	Prompt    string `json:"prompt"`
	Upstream  string `json:"upstream,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Skill     string `json:"skill,omitempty"`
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
	HandoffSummary  string   `json:"handoff_summary,omitempty"`
	Aside           bool     `json:"aside,omitempty"`
	// An omitted NextTurn preserves hosted continuation's next-turn-only behavior.
	NextTurn   *bool    `json:"next_turn,omitempty"`
	Questions  bool     `json:"questions,omitempty"`
	Detail     bool     `json:"detail,omitempty"`
	ReadOnly   bool     `json:"read_only,omitempty"`
	MCPServers []string `json:"mcp_servers,omitempty"`
	AxonMCP    string   `json:"axon_mcp,omitempty"`
	Background bool     `json:"background,omitempty"`

	Attachments []string `json:"attachments,omitempty"`
	// TimeoutMS bounds the run; 0 selects the host's default. Values over
	// the host's maximum are rejected.
	TimeoutMS      int64  `json:"timeout_ms,omitempty"`
	Workspace      string `json:"workspace,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	ExpectedRunID  string `json:"expected_run_id,omitempty"`
}

type AgentTurnRequest struct {
	StartRequest
	ProjectID   string `json:"project_id"`
	AssistantID string `json:"assistant_id"`
}

type RunsResponse struct {
	Runs []Snapshot `json:"runs"`
}

type SteerRequest struct {
	// RequestID deduplicates a resend: the same ID with the same message
	// reports the steering already recorded. Same rules as
	// StartRequest.RequestID.
	RequestID string `json:"request_id"`
	// Message is the steering text, at most 16 KiB of UTF-8. It is never
	// sent back.
	Message string `json:"message"`
}

type SteerResponse struct {
	SteeringID string `json:"steering_id"`
	Duplicate  bool   `json:"duplicate,omitempty"`
	// State is "pending", "delivered" or "undelivered".
	State string `json:"state"`
}

type HostInfo struct {
	ManualRestart   bool      `json:"manual_restart,omitempty"`
	Version         string    `json:"version,omitempty"`
	Revision        string    `json:"revision,omitempty"`
	LatestVersion   string    `json:"latest_version,omitempty"`
	ReleaseURL      string    `json:"release_url,omitempty"`
	UpdateAvailable bool      `json:"update_available,omitempty"`
	UpdatePending   bool      `json:"update_pending,omitempty"`
	InstanceID      string    `json:"instance_id"`
	PID             int       `json:"pid"`
	StartedAt       time.Time `json:"started_at"`
	Durable         bool      `json:"durable"`
	Workspace       string    `json:"workspace,omitempty"`
	Attachments     bool      `json:"attachments,omitempty"`
	Skills          bool      `json:"skills,omitempty"`
	Questions       bool      `json:"questions,omitempty"`
	// MCPDefinitions reports a host that takes MCP definitions with a URL or
	// a command that is not an absolute path.
	MCPDefinitions bool `json:"mcp_definitions,omitempty"`
	AxonMCP        bool `json:"axon_mcp,omitempty"`
	MCPHealth      bool `json:"mcp_health,omitempty"`
}

type StartResponse struct {
	Run       Snapshot `json:"run"`
	Duplicate bool     `json:"duplicate,omitempty"`
}

type Status string

const (
	StatusActive   Status = "active"
	StatusStopping Status = "stopping"
	StatusEnded    Status = "ended"
)

type Snapshot struct {
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	RunID       string       `json:"run_id"`
	Workspace   string       `json:"workspace,omitempty"`
	// OwnerWorkspace names the checkout whose socket serves this run.
	OwnerWorkspace string `json:"owner_workspace,omitempty"`
	SideOf         string `json:"side_of,omitempty"`
	SideKind       string `json:"side_kind,omitempty"`
	// Accepted-turn metadata is available on the local socket only.
	HandoffOf      string `json:"handoff_of,omitempty"`
	RecordBytes    int    `json:"record_bytes,omitempty"`
	SwitchedFrom   string `json:"switched_from,omitempty"`
	FollowsRunID   string `json:"follows_run_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	Saved          bool   `json:"saved,omitempty"`
	NotOwned       bool   `json:"not_owned,omitempty"`
	Cursor         uint64 `json:"cursor"`
	Status         Status `json:"status"`
	Upstream       string `json:"upstream,omitempty"`
	Model          string `json:"model,omitempty"`
	// State is the latest progress state (see the inference package):
	// "requesting", "waiting", "streaming", "stopping" or "running_tool".
	State  string  `json:"state,omitempty"`
	Text   string  `json:"text,omitempty"`
	Result *Result `json:"result,omitempty"`
}

type EventKind string

const (
	EventDiagnostic EventKind = "diagnostic"
	EventStarted    EventKind = "started"
	EventState      EventKind = "state"
	EventText       EventKind = "text"
	EventReasoning  EventKind = "reasoning"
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
	State      string      `json:"state,omitempty"`
	Text       string      `json:"text,omitempty"`
	Request    *Request    `json:"request,omitempty"`
	Tool       *Tool       `json:"tool,omitempty"`
	Steering   *Steering   `json:"steering,omitempty"`
	Result     *Result     `json:"result,omitempty"`

	ProjectSession *ProjectSession `json:"project_session,omitempty"`
}

// DelegationProgress reports delivery or waiting without exposing a child transcript.
type DelegationProgress struct {
	Phase       string `json:"phase"`
	ChildRunID  string `json:"child_run_id,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
	Superseded  bool   `json:"superseded,omitempty"`
	Outstanding int    `json:"outstanding,omitempty"`
}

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

type RunSettings struct {
	EndpointSource string  `json:"endpoint_source,omitempty"`
	Upstream       Setting `json:"upstream"`
	Model          Setting `json:"model"`
	Effort         Setting `json:"effort"`
}

type Setting struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

type ActiveSkill struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type ContextMask struct {
	RequestID    string `json:"request_id"`
	Masked       int    `json:"masked"`
	MaskedBytes  int    `json:"masked_bytes"`
	ContextBytes int    `json:"context_bytes"`
	Limit        int    `json:"limit"`
}

type RunActivity struct {
	Requests     int                `json:"requests"`
	Usage        *Usage             `json:"usage,omitempty"`
	UsagePartial bool               `json:"usage_partial,omitempty"`
	Operation    *OperationActivity `json:"operation,omitempty"`
}

type OperationActivity struct {
	Tool
	Action           string      `json:"action,omitempty"`
	Command          string      `json:"command,omitempty"`
	Cwd              string      `json:"cwd,omitempty"`
	Path             string      `json:"path,omitempty"`
	Stdout           string      `json:"stdout,omitempty"`
	Stderr           string      `json:"stderr,omitempty"`
	PreviewTruncated bool        `json:"preview_truncated,omitempty"`
	Arguments        string      `json:"arguments,omitempty"`
	Result           *ToolResult `json:"result,omitempty"`
}

type ToolResult struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

type Request struct {
	RequestID string `json:"request_id"`
	Number    int    `json:"number"`
}

type Tool struct {
	OperationID string `json:"operation_id"`
	// ParentID is the code operation whose script made this call, if any.
	ParentID    string `json:"parent_id,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
	Name        string `json:"name"`
	Phase       string `json:"phase"`
	Outcome     string `json:"outcome,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
	ElapsedMS   int64  `json:"elapsed_ms,omitempty"`
	ChangedPath string `json:"changed_path,omitempty"`
	ShellStatus string `json:"shell_status,omitempty"`
	MCPStatus   string `json:"mcp_status,omitempty"`
	MCPTool     string `json:"mcp_tool,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
}

type Steering struct {
	Phase     string `json:"phase"`
	ID        string `json:"id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Position  int    `json:"position,omitempty"`
	Tool      string `json:"tool,omitempty"`

	Notification bool `json:"notification,omitempty"`
}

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
	Usage           *Usage   `json:"usage,omitempty"`
	UsagePartial    bool     `json:"usage_partial,omitempty"`
	Requests        int      `json:"requests,omitempty"`
	ToolCalls       int      `json:"tool_calls,omitempty"`
	Failure         *Failure `json:"failure,omitempty"`
}

type Usage struct {
	Input      int      `json:"input"`
	Output     int      `json:"output"`
	CacheRead  int      `json:"cache_read"`
	CacheWrite int      `json:"cache_write"`
	Cost       *float64 `json:"cost,omitempty"`
}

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

type ErrorCode string

const (
	CodeInvalidConfiguration          ErrorCode = "invalid_configuration"
	CodeInvalidRequest                ErrorCode = "invalid_request"
	CodeUnknownRun                    ErrorCode = "unknown_run"
	CodeRequestConflict               ErrorCode = "request_conflict"
	CodeNotOwner                      ErrorCode = "not_owner"
	CodeWorkspaceMismatch             ErrorCode = "workspace_mismatch"
	CodeConversationBusy              ErrorCode = "conversation_busy"
	CodeNotResponsible                ErrorCode = "not_responsible"
	CodeStaleRevision                 ErrorCode = "stale_revision"
	CodeUnknownConversation           ErrorCode = "unknown_conversation"
	CodeNotSteerable                  ErrorCode = "not_steerable"
	CodeBusy                          ErrorCode = "busy"
	CodeSomaEnrollmentRequiresPairing ErrorCode = "soma_enrollment_requires_pairing"
	CodeSomaEnrollmentUnavailable     ErrorCode = "soma_enrollment_unavailable"
	CodeShuttingDown                  ErrorCode = "shutting_down"
	CodeInternal                      ErrorCode = "internal"
)

type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

type ErrorResponse struct {
	Error Error `json:"error"`
}

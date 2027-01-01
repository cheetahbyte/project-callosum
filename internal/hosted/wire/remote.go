package wire

const (
	CodeUnauthenticated ErrorCode = "unauthenticated"
	CodeRevoked         ErrorCode = "revoked"
)

const (
	CloseRevoked      = 4001
	CloseOverloaded   = 4002
	CloseHeartbeat    = 4003
	CloseShuttingDown = 1001
)

const (
	MessageSubscribe   = "subscribe"
	MessageUnsubscribe = "unsubscribe"
)

// ClientMessage is one message from a client on the subscription socket.
// Exactly one of RunID and Runs selects what it applies to.
type ClientMessage struct {
	Type  string `json:"type"`
	RunID string `json:"run_id,omitempty"`
	Runs  bool   `json:"runs,omitempty"`
	// After resumes a run after this cursor, which the client received from
	// the host with instance ID Instance. Without After the subscription
	// begins with a snapshot.
	After    *uint64 `json:"after,omitempty"`
	Instance string  `json:"instance,omitempty"`
}

const (
	MessageHello        = "hello"
	MessageFrame        = "frame"
	MessageReset        = "reset"
	MessageRuns         = "runs"
	MessageUnsubscribed = "unsubscribed"
	MessageError        = "error"
)

const (
	ResetCursor  = "cursor_unavailable"
	ResetRestart = "restart"
)

type ServerMessage struct {
	Type string `json:"type"`
	// Host is set for MessageHello.
	Host *HostInfo `json:"host,omitempty"`
	// RunID names the run of MessageFrame, MessageReset, MessageError and
	// MessageUnsubscribed; empty for the run list.
	RunID string `json:"run_id,omitempty"`
	// Frame is set for MessageFrame and MessageReset (a snapshot).
	Frame *Frame `json:"frame,omitempty"`
	// Reason is set for MessageReset.
	Reason string `json:"reason,omitempty"`
	// Runs is set for MessageRuns: every active run, oldest first. It is
	// sent on subscribing and whenever a run starts, stops or ends.
	Runs []Snapshot `json:"runs,omitempty"`
	// Error is set for MessageError; the subscription it names is not open.
	Error *Error `json:"error,omitempty"`
}

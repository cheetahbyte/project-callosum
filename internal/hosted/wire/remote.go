package wire

// # Remote clients
//
// A host can also serve paired network clients (spec 0017) over TLS with a
// pinned certificate, with the same routes and semantics as the socket.
// Every request carries "Authorization: Bearer <token>"; a missing,
// unknown or revoked credential, or a token in the URL, is refused with
// CodeUnauthenticated or CodeRevoked before the host sees the request.
//
// Request IDs of a remote client are scoped to that client: the same ID
// from two clients names two commands, and a client never learns about or
// adopts another client's command by guessing its ID. Within one client a
// request ID keeps the socket's rules, across reconnects and host restarts.
//
// One more route upgrades to a WebSocket for live subscriptions:
//
//	GET /v1/subscribe -> WebSocket of ClientMessage in, ServerMessage out
//
// The first message is MessageHello with the host's identity. A client
// subscribes to the runs it names, or to the list of active runs, and
// receives nothing else. Frames of a subscribed run follow the events
// stream's rules: with After the host replays the events after it, then
// continues live; when it cannot (a cursor outside the retained window, or
// Instance naming an earlier host), the first message is MessageReset with
// a snapshot, which replaces what the client knew. Without After the first
// frame is a snapshot. The handoff from snapshot to live events loses and
// repeats nothing.
//
// Each connection has a bounded output queue. A client that cannot keep
// up is disconnected with CloseOverloaded and recovers by cursor or reset;
// it never delays a run or another client. The host pings every
// connection and drops one that does not answer in time. Revoking a
// credential closes its connections with CloseRevoked and discards their
// queued output. A disconnect never cancels a run.

// Refusal codes of the remote transport, in addition to the socket's.
const (
	// CodeUnauthenticated is 401 (400 for a token in the URL): the
	// credential is missing, malformed or unknown.
	CodeUnauthenticated ErrorCode = "unauthenticated"
	// CodeRevoked is 401: the credential was revoked.
	CodeRevoked ErrorCode = "revoked"
)

// WebSocket close codes the host sends.
const (
	CloseRevoked    = 4001 // the client's credential was revoked
	CloseOverloaded = 4002 // the client did not keep up with its output
	CloseHeartbeat  = 4003 // the client did not answer a ping in time
	// CloseShuttingDown uses the standard "going away" code.
	CloseShuttingDown = 1001
)

// ClientMessage types.
const (
	MessageSubscribe   = "subscribe"
	MessageUnsubscribe = "unsubscribe"
)

// ClientMessage is one message from a client on the subscription socket.
// Exactly one of RunID and Runs selects what it applies to.
type ClientMessage struct {
	Type  string `json:"type"`
	RunID string `json:"run_id,omitempty"`
	// Runs selects the list of active runs (MessageRuns).
	Runs bool `json:"runs,omitempty"`
	// After resumes a run after this cursor, which the client received from
	// the host with instance ID Instance. Without After the subscription
	// begins with a snapshot.
	After    *uint64 `json:"after,omitempty"`
	Instance string  `json:"instance,omitempty"`
}

// ServerMessage types.
const (
	MessageHello        = "hello"
	MessageFrame        = "frame"
	MessageReset        = "reset"
	MessageRuns         = "runs"
	MessageUnsubscribed = "unsubscribed"
	MessageError        = "error"
)

// Reset reasons.
const (
	// ResetCursor: the cursor is outside the retained window, or the run is
	// reported from the work history, which keeps no events.
	ResetCursor = "cursor_unavailable"
	// ResetRestart: the cursor came from another host instance.
	ResetRestart = "restart"
)

// ServerMessage is one message from the host on the subscription socket.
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

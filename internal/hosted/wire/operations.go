package wire

import "time"

// # Tool operations of a run
//
// A durable host reads a run's tool operations from the work history, on the
// socket only:
//
//	GET /v1/runs/{id}/operations[?after=SEQ][&limit=N] -> OperationsResponse
//
// They come in the order they started, limit of them (default 200, at most
// 500) after the one with Seq after. An operation is listed once, in its latest
// state, so a client that got a snapshot reads the pages and then applies the
// events that follow the snapshot's cursor by operation ID: nothing is missed,
// and an event can only repeat or advance what a page said, except that a
// started or running event may come late for a finished operation.

// PhaseUnsettled is the Tool.Phase of an operation without a recorded result
// in a run that ended: it may have taken effect.
const PhaseUnsettled = "unsettled"

// Bounds of a page.
const (
	DefaultPage = 200
	MaxPage     = 500
)

// ToolOperation is the latest state of one operation. History keeps no
// Truncated, MCPStatus or MCPTool, nor the ChangedPath of a remote edit; they
// are set only for operations the host reported recently.
type ToolOperation struct {
	Tool
	// Seq orders the operations of a run; it has gaps.
	Seq       int64     `json:"seq"`
	StartedAt time.Time `json:"started_at,omitzero"`
	// Effect is "none", "confirmed", "unknown" or "untracked", and empty
	// while the operation works.
	Effect string `json:"effect,omitempty"`
}

// OperationsResponse is one page. Next continues it as after; 0 is the end.
type OperationsResponse struct {
	Operations []ToolOperation `json:"operations"`
	Next       int64           `json:"next,omitempty"`
}

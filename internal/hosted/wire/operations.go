package wire

import "time"

const PhaseUnsettled = "unsettled"

const (
	DefaultPage = 200
	MaxPage     = 500
)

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

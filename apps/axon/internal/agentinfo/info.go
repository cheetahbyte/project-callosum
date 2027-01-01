// Package agentinfo holds the values that describe a subagent's run to a
// viewer. It runs nothing.
package agentinfo

import (
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

// State describes the current stage of a subagent run.
type State string

// These states cover active, waiting, and finished subagent runs.
const (
	StateWorking    State = "working"
	StateNeedsInput State = "needs input"
	StateCompleted  State = "completed"
	StateFailed     State = "failed"
	StateStopped    State = "stopped"
	StatePaused     State = "paused"
)

// Info is one child of the session as the agents view shows it.
type Info struct {
	ID          string
	ParentID    string // empty for top-level runs
	CanDelegate bool
	Nick        string // the name it is shown under, from the agentNames setting
	Name        string // the definition's name
	Description string
	Model       string
	State       State
	// Activity is one line: a working child's latest tool call as render
	// writes it, or "Thinking…"; a waiting child's question; a completed
	// child's first result line; a failed child's error.
	Activity string
	// Detail is the full question, result, or error; empty while working.
	Detail   string
	Started  time.Time
	Ended    time.Time // zero while the child is live
	ToolUses int
	Usage    core.Usage
}

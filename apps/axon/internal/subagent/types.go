// Package subagent runs subagents in the parent's process.
package subagent

import (
	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/agentinfo"
)

// The value types live in packages that clients can import without the
// execution code.
type (
	// Definition describes a subagent's role and configuration.
	Definition = agentdef.Definition
	// State describes the current stage of a subagent run.
	State = agentinfo.State
	// Info is one child of the session as the agents view shows it.
	Info = agentinfo.Info
)

// These states cover active, waiting, and finished subagent runs.
const (
	StateWorking    = agentinfo.StateWorking
	StateNeedsInput = agentinfo.StateNeedsInput
	StateCompleted  = agentinfo.StateCompleted
	StateFailed     = agentinfo.StateFailed
	StateStopped    = agentinfo.StateStopped
	StatePaused     = agentinfo.StatePaused
)

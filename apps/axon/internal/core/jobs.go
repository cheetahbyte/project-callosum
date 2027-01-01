package core

import (
	"fmt"
	"time"
)

// JobInfo describes a command that moved to the background. Commands that
// finish in the foreground get no id and are not listed.
type JobInfo struct {
	ID          string // "bg-N", given when the command is detached
	Command     string
	Description string
	Cwd         string
	LogPath     string
	State       string // "running", "exited", "killed", "timed_out", "failed"
	ExitCode    int
	Error       string // State "failed"
	Started     time.Time
	Ended       time.Time
}

const (
	OutcomeExit      = "exit"
	OutcomeSignal    = "signal"
	OutcomeTimeout   = "timeout"
	OutcomeCancelled = "cancelled"
	OutcomeUnknown   = "unknown"
)

// Outcome describes how a process settled.
type Outcome struct {
	Kind string `json:"kind"`
	Code int    `json:"code"`
}

// String formats the outcome for display.
func (o Outcome) String() string {
	if o.Kind == OutcomeExit {
		return fmt.Sprintf("exit %d", o.Code)
	}
	return o.Kind
}

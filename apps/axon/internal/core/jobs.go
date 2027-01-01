package core

import (
	"context"
	"fmt"
	"io"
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

// JobSpec is one command to run in its own process group.
type JobSpec struct {
	// Started is called when the shell starts; its settle function is called once at its end.
	Started     func() (settle func(Outcome))
	Command     string
	Description string
	Dir         string
	// Timeout kills the group, measured from the start, also after the
	// command is detached. Zero means none.
	Timeout time.Duration
	// Log receives all output and is closed when the output ends, or when the
	// command cannot start. Nil: the manager creates a log file.
	Log     io.WriteCloser
	LogPath string // the file Log writes, "" when there is none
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

// JobEnd is how a command that finished in the foreground ended.
// ShellExited is when the shell exited, measured from the start, if it
// exited before a timeout; zero otherwise.
type JobEnd struct {
	Outcome     Outcome
	ExitCode    int
	TimedOut    bool
	Cancelled   bool
	ShellExited time.Duration
	Elapsed     time.Duration
}

// Jobs starts, tracks, and stops shell jobs.
type Jobs interface {
	// Start runs a command detached at once.
	Start(spec JobSpec) (JobInfo, error)
	// Run runs a command in the foreground and detaches it when it is still
	// running after after; zero never detaches. When it returns not
	// detached, no further output reaches spec.Log. Ending ctx kills the
	// command unless it was detached.
	Run(ctx context.Context, spec JobSpec, after time.Duration) (info JobInfo, end JobEnd, detached bool, err error)
	Kill(id string) bool // false when id is not a running detached job
	List() []JobInfo     // detached jobs in detach order
	Running() int        // detached jobs still running
}

// Package terminal is the interactive Callosum terminal: a read loop that
// sends turns through a Transport and renders their progress.
package terminal

import (
	"context"
	"io"
	"strconv"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// Access is the tool grant repeated for every run of a session.
type Access = workspace.Grant

// Access modes, named like the command's tool flags.
const (
	AccessNone     = workspace.None
	AccessReadOnly = workspace.ReadOnly
	AccessWrite    = workspace.Write
	AccessNative   = workspace.Native
)

// Budget is the run limits repeated for every ordinary turn of a session.
// A zero field leaves the command's default.
type Budget struct {
	Timeout     time.Duration
	MaxRequests int
	MaxCalls    int
}

// flags returns b as the command's flags, naming only the fields set.
func (b Budget) flags() []string {
	var args []string
	if b.Timeout > 0 {
		args = append(args, "--timeout", b.Timeout.String())
	}
	if b.MaxRequests > 0 {
		args = append(args, "--max-requests", strconv.Itoa(b.MaxRequests))
	}
	if b.MaxCalls > 0 {
		args = append(args, "--max-calls", strconv.Itoa(b.MaxCalls))
	}
	return args
}

// Turn is one prompt.
type Turn struct {
	Prompt       string
	Conversation string // empty starts a new conversation
	Access       Access
	Budget       Budget // ignored with FollowUpRun: a follow-up takes no limits
	FollowUpRun  string // require this live run; never continue its conversation
	Workspace    string // the directory the turn runs in; empty inherits the client's
}

// EventKind classifies an Event.
type EventKind int

// Event kinds.
const (
	EventText     EventKind = iota // answer text
	EventProgress                  // a progress report from the command
	EventNotice                    // a diagnostic line, shown as is
)

// Event is something a turn reported while it ran.
type Event struct {
	Kind EventKind
	Text string // answer text, or a notice line
	// Progress, as far as the command reported it:
	Conversation, Run string
	Request           int // request number, counting from 1
	Tool, Outcome     string
	State             string
}

// Result is how a turn ended.
type Result struct {
	Conversation, Run, Outcome string // Outcome as the command names it
	ExitCode                   int
	Elapsed, Tokens            string // display values from the command's report
	Killed                     bool   // did not stop within the grace period
}

// Transport reaches Callosum.
type Transport interface {
	// Send runs one turn, calling observe in order from one goroutine.
	// Cancelling ctx interrupts the run and Send still returns its Result.
	// The error is for a turn that could not be started or observed.
	Send(ctx context.Context, turn Turn, observe func(Event)) (Result, error)
	// Inspect runs a command that contacts no model ("resume", "history", "steer")
	// in the directory workspace (empty inherits the client's) and writes
	// its output to out and its diagnostics to diag.
	Inspect(ctx context.Context, workspace string, out, diag io.Writer, args ...string) error
}

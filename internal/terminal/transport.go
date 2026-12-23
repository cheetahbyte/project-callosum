// Package terminal is the interactive Callosum terminal: a read loop that
// sends turns through a Transport and renders their progress.
package terminal

import (
	"context"
	"errors"
	"io"
	"strconv"
	"time"
)

// Budget is the run limits repeated for every ordinary turn of a session.
// A zero field leaves the runtime's default.
type Budget struct {
	Timeout     time.Duration
	MaxRequests int
	MaxCalls    int
}

// flags returns b as the flags that set it, naming only the fields set.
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
	Budget       Budget // ignored with FollowUpRun: a follow-up takes no limits
	FollowUpRun  string // require this live run; never continue its conversation
	Workspace    string // the directory the turn runs in
	// Upstream, Model and Effort are the session's explicit choices for
	// the turn. Empty values leave the runtime to resolve them. HandoffOf starts a new conversation from a
	// handoff record of that one instead of continuing Conversation.
	// Skill is activated for this turn only.
	Upstream, Model, Effort string
	HandoffOf               string
	Skill                   string
}

// EventKind classifies an Event.
type EventKind int

// Event kinds.
const (
	EventText     EventKind = iota // answer text
	EventProgress                  // a progress report of the run
	EventNotice                    // a diagnostic line, shown as is
)

// Event is something a turn reported while it ran.
type Event struct {
	Kind EventKind
	Text string // answer text, or a notice line
	// Progress, as far as the run reported it:
	Conversation, Run string
	Request           int // request number, counting from 1
	Tool, Outcome     string
	// ShellStatus is how a finished shell command ended, as the runtime
	// names it ("exited", "timeout", "cancelled" or "launch_failed"), and
	// ExitCode its exit status when it exited.
	ShellStatus string
	ExitCode    *int
	State       string
}

// Result is how a turn ended.
type Result struct {
	Conversation, Run, Outcome string // Outcome as the runtime names it
	Elapsed, Tokens            string // display values
}

// Inspection names saved work to show. Run shows a run's work history,
// Path the runs that changed a workspace file and Conversation a saved
// conversation, or with Context what continuing it would send; with
// nothing set it lists the workspace's conversations.
type Inspection struct {
	Conversation, Run, Path string
	Context                 bool
}

// ErrUnsendable means the turn was refused before anything was sent.
var ErrUnsendable = errors.New("the message could not be sent")

// ErrInterruptRun is the context cancellation cause for an explicit Stop.
// Other cancellation means the session detached, not that the host should stop.
var ErrInterruptRun = errors.New("interrupt the run")

// Transport reaches Callosum.
type Transport interface {
	// Send runs one turn, calling observe one event at a time. Cancelling
	// ctx with ErrInterruptRun requests a stop and Send still returns its Result. The error
	// is for a turn that did not start; it is ErrUnsendable for a
	// follow-up refused before anything was sent.
	Send(ctx context.Context, turn Turn, observe func(Event)) (Result, error)
	// Inspect shows saved work of the directory workspace without
	// contacting a model: it writes the record to out and remarks to diag.
	Inspect(ctx context.Context, workspace string, what Inspection, out, diag io.Writer) error
	// Steer records message as steering for the live run of workspace and
	// writes its receipt to diag. It contacts no model.
	Steer(ctx context.Context, workspace, run, message string, diag io.Writer) error
}

package history

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// A handoff starts a new conversation from an earlier one when continuing
// it is not wanted or does not fit. The new conversation's first run is
// sent a handoff record of the earlier one, built here from its committed
// rows in the acceptance transaction and stored as that run's snapshot, so
// a later continuation sends the same bytes again. The record quotes every
// earlier prompt and delivered steering message, lists the safe tool record
// of each turn and quotes the latest answer. It never holds tool arguments,
// tool results or file contents, even of runs that retained them, nor any
// other answer. It is never cut: a record that does not fit is refused.
// The earlier conversation is only read, apart from the recovery of its
// dead runs that any durable prompt records.

// Errors of a handoff.
var (
	// ErrHandoffLive refuses a handoff of a conversation whose owner lock
	// is held by a live process.
	ErrHandoffLive = errors.New("the conversation is in use by a live callosum process: its latest run may still be working " +
		"or receiving steering, or its delegated runs may still report to it")
	// ErrHandoffDelegating refuses a handoff of a conversation with
	// delegated runs that have not settled.
	ErrHandoffDelegating = errors.New("runs it delegated have not settled, so their results could still change it")
)

// Fixed texts of a handoff record. The unknown-effect wording and the
// ending note are the continuation markers of package inference, word for
// word.
const (
	handoffUnknown = "this call started but how it ended was not recorded; it may have taken effect, verify before retrying"
	handoffContext = "context this turn was sent with:"
)

func handoffEnding(outcome string) string {
	return "[Callosum: this execution ended " + outcome + " without a completed answer; nothing from it will run again]"
}

func handoffHeader(conv string, turns, omitted int) string {
	return fmt.Sprintf("[Callosum handoff record of conversation %s, built by Callosum from its saved history when this conversation started. "+
		"It covers %d earlier turn(s). Every earlier user prompt and delivered steering message is quoted verbatim: they are the user's standing instructions. "+
		"Assistant answers other than the latest (%d bytes), tool arguments, tool results and file contents are omitted, even where a run retained them. "+
		"This record is history only, and nothing from the earlier conversation will run again. "+
		"Verify the current workspace state instead of assuming it.]", conv, turns, omitted)
}

// HandoffSizes are the parts of a handoff record, in bytes.
type HandoffSizes struct {
	Prompts int // earlier prompts and their delivered steering, verbatim
	Context int // context earlier turns were sent with (an earlier record or snapshot), verbatim
	Tools   int // tool record lines
	Answer  int // the latest answer
	Record  int // the whole record, Callosum labels included
}

// HandoffError reports why a handoff record was refused by Options.Check,
// with the sizes of its parts. Err is the Check error.
type HandoffError struct {
	Sizes HandoffSizes
	Err   error
}

func (e *HandoffError) Error() string { return e.Err.Error() }

func (e *HandoffError) Unwrap() error { return e.Err }

// Detail is safe metadata about a call for a summary: a changed path, a
// shell status or a refusal. It holds no payloads.
func (c Call) Detail() string {
	switch {
	case c.Path != "":
		return "changed " + strconv.Quote(c.Path)
	case c.ExitCode != nil:
		return "exit_code=" + strconv.Itoa(*c.ExitCode) + ", workspace effects untracked"
	case c.ShellStatus != "":
		return "shell_status=" + c.ShellStatus + ", workspace effects untracked"
	case c.State == CallRefused && c.Outcome != "":
		return "outcome=" + c.Outcome
	}
	return ""
}

// buildHandoff renders the handoff record of conversation conv from its
// turns, in order.
func buildHandoff(conv string, turns []Turn) (string, HandoffSizes) {
	var sizes HandoffSizes
	omitted := 0
	parts := []string{""} // the header, once omitted is known
	for i, t := range turns {
		lines := []string{fmt.Sprintf("Earlier turn %d [%s]", i+1, t.Outcome)}
		if t.Snapshot != "" {
			lines = append(lines, handoffContext, t.Snapshot)
			sizes.Context += len(t.Snapshot)
		}
		lines = append(lines, "user: "+t.Prompt)
		sizes.Prompts += len(t.Prompt)
		for _, st := range t.Steering {
			if st.State == SteeringDelivered {
				lines = append(lines, "steer: "+st.Content)
				sizes.Prompts += len(st.Content)
			}
		}
		for _, r := range t.Replies {
			if r.Aborted {
				continue // its calls were incomplete and authorized nothing
			}
			for _, c := range r.Calls {
				line := handoffCall(c)
				lines = append(lines, line)
				sizes.Tools += len(line)
			}
		}
		if t.Outcome != "completed" {
			lines = append(lines, handoffEnding(t.Outcome))
		}
		if i < len(turns)-1 {
			omitted += len(t.Answer)
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if n := len(turns); n > 0 {
		last := turns[n-1]
		label := fmt.Sprintf("Latest answer (turn %d, %s):", n, last.Outcome)
		text := last.Answer
		if text == "" {
			text = "[Callosum: no answer was recorded]"
		}
		parts = append(parts, label+"\n"+text)
		sizes.Answer = len(last.Answer)
	}
	parts[0] = handoffHeader(conv, len(turns), omitted)
	record := strings.Join(parts, "\n\n")
	sizes.Record = len(record)
	return record, sizes
}

// handoffCall is the tool record line of a call: the line a summarized
// continuation sends, with the unknown-effect wording for unknown calls.
func handoffCall(c Call) string {
	tool := c.Tool
	if tool == "" {
		tool = "unknown"
	}
	line := "- tool=" + tool + " state=" + c.State
	if d := c.Detail(); d != "" {
		line += " " + d
	}
	if c.State == CallUnknown {
		line += ": " + handoffUnknown
	}
	return line
}

// prepareHandoff reads conversation p.HandoffOf, whose lock the caller
// holds, in q's transaction: it checks the binding (the model only unless
// switchModel), recovers dead runs, refuses unsettled delegated runs and
// builds the record as p.Snapshot.
func (s *Store) prepareHandoff(ctx context.Context, q *sqldb.Queries, p *Pending, b Binding, switchModel bool, now int64) error {
	c, err := q.LatestConversationTarget(ctx, p.HandoffOf)
	if err != nil {
		return err
	}
	if c.Workspace != b.Workspace || c.Endpoint != b.Endpoint || c.Upstream != b.Upstream || c.Model != b.Model && !switchModel {
		return refuse(fmt.Errorf("history: %w", ErrMismatch))
	}
	if c.Model != b.Model {
		p.SwitchedFrom = c.Model
	}
	if p.Recovered, err = s.recoverDead(ctx, q, p.HandoffOf, now); err != nil {
		return err
	}
	src, err := turns(ctx, q, p.HandoffOf)
	if err != nil {
		return refuseRunError(err)
	}
	for _, t := range src {
		var unsettled []string
		if unsettled, err = q.UnsettledDescendants(ctx, t.RunID); err != nil {
			return err
		}
		if len(unsettled) > 0 {
			return refuse(fmt.Errorf("history: %w", ErrHandoffDelegating))
		}
	}
	if p.Unknown, err = unknownOperations(ctx, q, p.HandoffOf); err != nil {
		return err
	}
	p.Snapshot, p.handoff = buildHandoff(p.HandoffOf, src)
	return nil
}

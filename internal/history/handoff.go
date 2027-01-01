package history

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

var (
	ErrHandoffLive = errors.New("the conversation is in use by a live callosum process: its latest run may still be working " +
		"or receiving steering, or its delegated runs may still report to it")
	ErrHandoffDelegating = errors.New("runs it delegated have not settled, so their results could still change it")
)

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

func summarizedHandoff(conv, summary string) string {
	return "[Callosum handoff from conversation " + conv + ": a model-written summary of its work, made when this conversation started. " +
		"The earlier conversation keeps its full history, and nothing from it will run again. " +
		"Verify the current workspace state instead of assuming it.]\n\n" + summary
}

type HandoffSizes struct {
	Prompts int
	Context int
	Tools   int
	Answer  int
	Record  int
}

type HandoffError struct {
	Sizes HandoffSizes
	Err   error
}

func (e *HandoffError) Error() string { return e.Err.Error() }

func (e *HandoffError) Unwrap() error { return e.Err }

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

func buildHandoff(conv string, turns []Turn) (string, HandoffSizes) {
	var sizes HandoffSizes
	omitted := 0
	parts := []string{""}
	for i, t := range turns {
		lines := []string{fmt.Sprintf("Earlier turn %d [%s]", i+1, t.Outcome)}
		if t.Snapshot != "" {
			lines = append(lines, handoffContext, t.Snapshot)
			sizes.Context += len(t.Snapshot)
		}
		lines = append(lines, t.promptLabel()+": "+t.Prompt)
		sizes.Prompts += len(t.Prompt)
		for _, st := range t.Steering {
			if st.State == SteeringDelivered && !st.Notification {
				lines = append(lines, "steer: "+st.Content)
				sizes.Prompts += len(st.Content)
			}
		}
		for _, r := range t.Replies {
			if r.Aborted {
				continue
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

func (s *Store) prepareHandoff(ctx context.Context, q *sqldb.Queries, p *Pending, b Binding, o Options, now int64) error {
	c, err := q.LatestConversationTarget(ctx, p.HandoffOf)
	if err != nil {
		return err
	}
	if c.Workspace != b.Workspace || c.Endpoint != b.Endpoint || c.Upstream != b.Upstream || c.Model != b.Model && !o.HandoffModel {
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
	if err = settledDescendants(ctx, q, src); err != nil {
		return err
	}
	if p.Unknown, err = unknownOperations(ctx, q, p.HandoffOf); err != nil {
		return err
	}
	if o.HandoffSummary != "" {
		p.Snapshot = summarizedHandoff(p.HandoffOf, o.HandoffSummary)
		p.handoff = HandoffSizes{Record: len(p.Snapshot)}
		return nil
	}
	p.Snapshot, p.handoff = buildHandoff(p.HandoffOf, src)
	return nil
}

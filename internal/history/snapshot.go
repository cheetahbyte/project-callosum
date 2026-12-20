package history

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// A contextual follow-up is answered from a snapshot of the live run's
// conversation, read from committed rows in the follow-up's acceptance
// transaction. It holds the earlier turns (prompts, answers, steering and a
// safe tool summary), the live run's objective, its steering and its
// progress as metadata. It never holds tool arguments, tool results, file
// contents, commands or output, or the live run's reply text, even for
// runs that retain context.

// MaxSnapshotBytes caps a follow-up snapshot.
const MaxSnapshotBytes = 32768

// Fixed snapshot texts.
const (
	snapshotHeader = "[Callosum snapshot of the conversation this message refers to, as recorded when it was sent. " +
		"It is context only: answering does not change that work. It holds no tool arguments, tool results, " +
		"file contents, commands or output, and no reply text of the live run.]"
	snapshotOmitted = "[Callosum: older turns were omitted to fit the snapshot limit]"
	snapshotCut     = "\n[Callosum: the snapshot was cut here to fit its limit]"
)

// buildSnapshot renders the snapshot of conversation conv whose latest run
// liveRun is working, capped at MaxSnapshotBytes.
func buildSnapshot(ctx context.Context, q *sqldb.Queries, conv, liveRun string) (string, error) {
	all, err := turns(ctx, q, conv)
	if err != nil {
		return "", err
	}
	var earlier []string
	var live *Turn
	for i := range all {
		if all[i].RunID == liveRun {
			live = &all[i]
			continue
		}
		earlier = append(earlier, turnSnapshot(i+1, all[i]))
	}
	if live == nil {
		return "", errors.New("the live run is not part of its conversation")
	}
	progress, err := liveSnapshot(ctx, q, *live)
	if err != nil {
		return "", err
	}
	return capSnapshot(earlier, progress), nil
}

// capSnapshot joins the parts, dropping the oldest earlier turns first and
// then cutting the text on a rune boundary.
func capSnapshot(earlier []string, live string) string {
	assemble := func(drop int) string {
		parts := []string{snapshotHeader}
		if drop > 0 {
			parts = append(parts, snapshotOmitted)
		}
		parts = append(parts, earlier[drop:]...)
		return strings.Join(append(parts, live), "\n\n")
	}
	for drop := 0; drop <= len(earlier); drop++ {
		if s := assemble(drop); len(s) <= MaxSnapshotBytes {
			return s
		}
	}
	s := assemble(len(earlier))
	cut := MaxSnapshotBytes - len(snapshotCut)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + snapshotCut
}

// turnSnapshot renders an earlier turn: its prompt, steering, a safe
// summary of its calls and its answer.
func turnSnapshot(n int, t Turn) string {
	lines := []string{fmt.Sprintf("Earlier turn %d [%s]", n, t.Outcome), "user: " + t.Prompt}
	for _, st := range t.Steering {
		lines = append(lines, fmt.Sprintf("steer [%s]: %s", st.State, st.Content))
	}
	for _, r := range t.Replies {
		for _, c := range r.Calls {
			lines = append(lines, "- "+callSummary(c))
		}
	}
	if t.Answer != "" {
		lines = append(lines, "assistant: "+t.Answer)
	}
	return strings.Join(lines, "\n")
}

// callSummary is safe metadata about a call: its tool, state and recorded
// effect, never its arguments or result.
func callSummary(c Call) string {
	line := "tool=" + c.Tool + " state=" + c.State
	if c.Path != "" {
		line += " path=" + strconv.Quote(c.Path)
	}
	if c.ShellStatus != "" {
		line += " shell_status=" + c.ShellStatus
	}
	if c.ExitCode != nil {
		line += " exit_code=" + strconv.Itoa(*c.ExitCode)
	}
	return line
}

// liveSnapshot renders the live run: its objective, steering, the number of
// requests sent and each operation as metadata.
func liveSnapshot(ctx context.Context, q *sqldb.Queries, live Turn) (string, error) {
	reqs, err := q.ListRequests(ctx, live.RunID)
	if err != nil {
		return "", err
	}
	ops, err := q.ListOperations(ctx, live.RunID)
	if err != nil {
		return "", err
	}
	changes, err := q.ListChanges(ctx, live.RunID)
	if err != nil {
		return "", err
	}
	paths := map[string]string{}
	for _, c := range changes {
		paths[c.OperationID] = c.Path
	}
	lines := []string{"Live run " + live.RunID + " [working]", "objective: " + live.Prompt}
	for _, st := range live.Steering {
		lines = append(lines, fmt.Sprintf("steer %s seq=%d [%s]: %s", st.ID, st.Seq, st.State, st.Content))
	}
	lines = append(lines, fmt.Sprintf("requests sent: %d", len(reqs)))
	for _, o := range ops {
		rec := operationRecord(o, false)
		line := "- operation tool=" + rec.Tool + " decision=" + rec.Decision
		if !o.SettledAt.Valid {
			lines = append(lines, line+" in progress")
			continue
		}
		line += " outcome=" + rec.Outcome + " effect=" + rec.Effect
		if p := paths[o.ID]; p != "" {
			line += " path=" + strconv.Quote(p)
		}
		if rec.ShellStatus != "" {
			line += " shell_status=" + rec.ShellStatus
		}
		if rec.ExitCode != nil {
			line += " exit_code=" + strconv.Itoa(*rec.ExitCode)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

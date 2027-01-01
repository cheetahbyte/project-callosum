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

const MaxSnapshotBytes = 32768

const (
	snapshotHeader = "[Callosum snapshot of the conversation this message refers to, as recorded when it was sent. " +
		"It is context only: answering does not change that work. It holds no tool arguments, tool results, " +
		"file contents, commands or output, and no reply text of the live run.]"
	snapshotOmitted = "[Callosum: older turns were omitted to fit the snapshot limit]"
	snapshotCut     = "\n[Callosum: the snapshot was cut here to fit its limit]"
)

func buildSnapshot(ctx context.Context, q *sqldb.Queries, conv, run string) (string, error) {
	all, err := turns(ctx, q, conv)
	if err != nil {
		return "", err
	}
	var earlier []string
	latest := ""
	for i := range all {
		text := turnSnapshot(i+1, all[i])
		if all[i].RunID != run {
			earlier = append(earlier, text)
			continue
		}
		if all[i].Outcome == OutcomeUnfinished {
			if text, err = liveSnapshot(ctx, q, all[i]); err != nil {
				return "", err
			}
		}
		latest = text
	}
	if latest == "" {
		return "", errors.New("the run is not part of its conversation")
	}
	return capSnapshot(earlier, latest), nil
}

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

func turnSnapshot(n int, t Turn) string {
	lines := []string{fmt.Sprintf("Earlier turn %d [%s]", n, t.Outcome), t.promptLabel() + ": " + t.Prompt}
	for _, st := range t.Steering {
		lines = append(lines, fmt.Sprintf("%s [%s]: %s", st.label(), st.State, st.Content))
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

func (t Turn) promptLabel() string {
	if t.Notification {
		return "notification"
	}
	return "user"
}

func (s Steering) label() string {
	if s.Notification {
		return "notification"
	}
	return "steer"
}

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
		lines = append(lines, fmt.Sprintf("%s %s seq=%d [%s]: %s", st.label(), st.ID, st.Seq, st.State, st.Content))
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

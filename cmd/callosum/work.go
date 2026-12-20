package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

const incomplete = `"incomplete record"`

// showWork prints the work history of a run (args: RUN_ID) or the runs that
// changed a path in this workspace (args: --path PATH). It reads the store
// only and dispatches nothing.
func showWork(args []string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, cwd, err := openHistory(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer func() { _ = store.Close() }()
	var lines []string
	if len(args) == 2 {
		lines, err = pathLines(ctx, store, cwd, args[1])
		if err == nil && len(lines) == 0 {
			_, _ = fmt.Fprintln(errOut, "No recorded run changed that path.")
		}
	} else {
		lines, err = runLines(ctx, store, args[0])
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return 1
		}
	}
	return 0
}

func runLines(ctx context.Context, store *history.Store, id string) ([]string, error) {
	rec, err := store.Inspect(ctx, id)
	if err != nil {
		return nil, err
	}
	outcome := rec.Outcome
	switch {
	case outcome != "":
	case rec.Recovery != nil:
		outcome = rec.Recovery.Disposition
	default:
		outcome = incomplete
	}
	state := outcome
	if rec.Outcome == "" {
		state += " last_state=" + rec.State
	}
	g := rec.Grant
	// A delegated run names its parent; its grant was derived from the
	// parent's, not given by the user (granter run:PARENT, via=delegation).
	delegated := " delegated_by=none"
	if rec.DelegatedBy != "" {
		delegated = fmt.Sprintf(" delegated_by=%s depth=%d allow_delegation=%t", rec.DelegatedBy, rec.Depth, rec.AllowDelegation)
	}
	grant := fmt.Sprintf("grant %s mode=%s scope=%s root=%q bounded=%t granter=%q via=%s duration=%s",
		g.ID, g.Mode, g.Scope, g.Root, g.Bounded, g.Granter, g.Via, g.Duration)
	if g.DerivedFrom != "" {
		grant += " derived_from=" + g.DerivedFrom
	}
	lines := []string{
		fmt.Sprintf("run %s conversation=%s instruction=%s#%d state=%s initiator=%s agent=%s instance=%s computer=%s workspace=%q provider=%s upstream=%q model=%q started=%s"+
			" live=%t follows=%s retained=%t request_id=%q cancel_accepted=%t format=%d side_of=%s side_kind=%s snapshot_bytes=%s handoff_of=%s",
			rec.RunID, rec.ConversationID, rec.ConversationID, rec.InstructionSeq, state, rec.Initiator, rec.AgentID, rec.InstanceID,
			rec.Computer, rec.Workspace, rec.Provider, rec.Upstream, rec.Model, rec.StartedAt.Format(time.RFC3339),
			rec.Live, orElse(rec.FollowsRunID, "none"), rec.Retained, rec.ClientRequest, rec.CancelAccepted, rec.Format, orElse(rec.SideOf, "none"),
			orElse(rec.SideKind, "none"), snapshotBytes(rec.SnapshotBytes), orElse(rec.HandoffOf, "none")) + delegated,
		grant,
	}
	for _, e := range rec.Entries {
		lines = append(lines, entryLine(e))
	}
	for _, c := range rec.Calls {
		lines = append(lines, callLine(c))
	}
	for _, s := range rec.Steering {
		lines = append(lines, fmt.Sprintf("steering %s seq=%d state=%s request=%s", s.ID, s.Seq, s.State, orElse(s.RequestID, "none")))
	}
	for _, c := range rec.Children {
		lines = append(lines, childLine(c))
	}
	if rec.Outcome == "" {
		lines = append(lines, recoveryLine(rec))
	}
	return append(lines, "outcome "+outcome), nil
}

// callLine shows a call of a committed reply with its state derived from
// the stored facts.
func callLine(c history.Call) string {
	line := fmt.Sprintf("call position=%d call=%q tool=%s state=%s", c.Position, c.CallID, c.Tool, c.State)
	if c.OperationID != "" {
		line += " operation=" + c.OperationID
	}
	if c.Path != "" {
		line += fmt.Sprintf(" path=%q", c.Path)
	}
	return line
}

// childLine shows a delegated child of the run, without brief or result.
func childLine(c history.ChildLink) string {
	return fmt.Sprintf("delegation child=%s depth=%d grant=%s allow_delegation=%t request=%s call=%q objective_rev=%d outcome=%s notice=%s delivered_request=%s superseded=%t",
		c.RunID, c.Depth, c.Mode, c.AllowDelegation, c.RequestID, c.CallID, c.ObjectiveRev, orElse(c.Outcome, "unfinished"), c.Notice,
		orElse(c.DeliveredRequest, "none"), c.Superseded)
}

// recoveryLine shows the recovery decision of a run without a terminal
// outcome. Inspection never records one.
func recoveryLine(rec history.RunRecord) string {
	r := rec.Recovery
	switch {
	case r != nil:
		return fmt.Sprintf("recovery disposition=%s confirmed=%d unknown=%d not_started=%d", r.Disposition, r.Confirmed, r.Unknown, r.NotStarted)
	case rec.Live:
		return "recovery none: the run is live"
	}
	return "recovery none: not yet recorded; the next durable prompt in this data directory records it"
}

func entryLine(e history.Entry) string {
	switch {
	case e.Request != nil:
		r := e.Request
		return fmt.Sprintf("request %s number=%d outcome=%s upstream=%s finish=%q input_tokens=%s output_tokens=%s cache_read=%s cache_write=%s",
			r.ID, r.Number, orElse(r.Outcome, "unknown"), r.Upstream, r.FinishReason,
			count(r.Usage.Input), count(r.Usage.Output), count(r.Usage.CacheRead), count(r.Usage.CacheWrite))
	case e.Operation != nil:
		o := e.Operation
		line := fmt.Sprintf("operation %s request=%s call=%q tool=%s decision=%s grant=%s outcome=%s effect=%s",
			o.ID, o.RequestID, o.CallID, o.Tool, o.Decision, o.GrantID, orElse(o.Outcome, "unsettled"), o.Effect)
		if o.ShellStatus != "" {
			line += " shell_status=" + o.ShellStatus
		}
		if o.ExitCode != nil {
			line += " exit_code=" + strconv.Itoa(*o.ExitCode)
		}
		return line
	default:
		c := e.Change
		return fmt.Sprintf("change operation=%s path=%q kind=%s before=%s after=%s",
			c.OperationID, c.Path, kind(c.Created), digest(c.Before), digest(&c.After))
	}
}

func pathLines(ctx context.Context, store *history.Store, cwd, arg string) ([]string, error) {
	rel, err := workspacePath(cwd, arg)
	if err != nil {
		return nil, err
	}
	changes, err := store.Changes(ctx, cwd, rel)
	if err != nil {
		return nil, err
	}
	lines := make([]string, len(changes))
	for i, c := range changes {
		lines[i] = fmt.Sprintf("%s conversation=%s instruction=%s#%d operation=%s kind=%s after=%s at=%s",
			c.RunID, c.ConversationID, c.ConversationID, c.InstructionSeq, c.OperationID, kind(c.Created), digest(&c.After), c.At.Format(time.RFC3339))
	}
	return lines, nil
}

// workspacePath resolves arg against cwd (already free of symlinks) and
// returns it as a slash-separated path inside the workspace. The parent
// directory is resolved when it exists, so a symlinked spelling of the
// workspace still matches; the file itself may be gone.
func workspacePath(cwd, arg string) (string, error) {
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	abs = filepath.Clean(abs)
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(dir, filepath.Base(abs))
	}
	rel, err := filepath.Rel(cwd, abs)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", errors.New("the path must name a file inside the current workspace")
	}
	return filepath.ToSlash(rel), nil
}

func snapshotBytes(n int) string {
	if n == 0 {
		return "none"
	}
	return strconv.Itoa(n)
}

func orElse(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func count(v *int64) string {
	if v == nil {
		return "missing"
	}
	return strconv.FormatInt(*v, 10)
}

func kind(created bool) string {
	if created {
		return "created"
	}
	return "replaced"
}

func digest(d *history.Digest) string {
	if d == nil {
		return "absent"
	}
	return "sha256:" + d.SHA256 + "/" + strconv.FormatInt(d.Size, 10)
}

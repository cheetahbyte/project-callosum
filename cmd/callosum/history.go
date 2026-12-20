package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

func openHistory(ctx context.Context) (*history.Store, string, error) {
	dir := os.Getenv("CALLOSUM_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, "", errors.New("set CALLOSUM_HOME to a private directory")
		}
		dir = filepath.Join(home, ".callosum")
	}
	if !filepath.IsAbs(dir) {
		return nil, "", errors.New("CALLOSUM_HOME must be absolute")
	}
	cwd, err := os.Getwd()
	if err == nil {
		cwd, err = filepath.EvalSymlinks(cwd)
	}
	if err != nil {
		return nil, "", errors.New("cannot resolve workspace")
	}
	store, err := history.Open(ctx, dir)
	return store, cwd, err
}

func inspect(id string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, cwd, err := openHistory(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer func() { _ = store.Close() }()
	if id == "" {
		rows, listErr := store.List(ctx, cwd)
		if listErr != nil {
			_, _ = fmt.Fprintln(errOut, "callosum:", listErr)
			return 1
		}
		for _, row := range rows {
			if _, writeErr := fmt.Fprintf(out, "%s\t%s\t%s\n", row.ID, row.Updated.Format(time.RFC3339), row.State); writeErr != nil {
				return 1
			}
		}
		if len(rows) == 0 {
			_, _ = fmt.Fprintln(errOut, "No saved conversations in this workspace.")
		}
		return 0
	}
	turns, err := store.Show(ctx, cwd, id)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	for _, turn := range turns {
		if _, writeErr := fmt.Fprintf(out, "user: %s\nassistant [%s]: %s\n", turn.Prompt, turn.Outcome, turn.Answer); writeErr != nil {
			return 1
		}
	}
	return 0
}

// wrapCall is a test seam: when set (only by tests), durable runs dispatch
// tool calls through wrapCall(workspace.Call).
var wrapCall func(toolCall) toolCall

// granter names the OS user who grants a run's access, or "" if unknown.
func granter() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}

// barrier is a test seam: when set (only by tests), durable runs call it at
// named points so that a test can kill the process there.
var barrier func(name string)

func hit(name string) {
	if barrier != nil {
		barrier(name)
	}
}

// durable holds the choices of a durable work invocation.
type durable struct {
	conversation string // blank for a new conversation
	access       inference.Access
	retain       bool
	requestID    string
	maxContext   int
}

// errStoreFailed ends a run whose work history could not be saved.
var errStoreFailed = errors.New("work history could not be saved; the run stopped and stays unfinished until the next durable prompt recovers it as interrupted")

func savedInvocation(d durable, diagnostics io.Writer) invocation {
	return func(ctx context.Context, cfg inference.Config, prompt string, obs inference.Observer) (inference.Result, error) {
		if err := inference.Validate(ctx, cfg, prompt); err != nil {
			return inference.Result{}, err
		}
		access := d.access
		var ws *localtools.Workspace
		var call toolCall
		if access != inference.AccessNone {
			w, err := openWorkspace(access)
			if err != nil {
				return inference.Result{}, err
			}
			defer func() { _ = w.Close() }()
			ws, call = w, w.Call
			if wrapCall != nil {
				call = wrapCall(call)
			}
		}
		store, cwd, err := openHistory(ctx)
		if err != nil && d.conversation != "" {
			return inference.Result{}, &exitError{code: 1, msg: fmt.Sprintf("cannot continue conversation %s: %v; nothing was sent", d.conversation, err)}
		}
		if err != nil {
			return inference.Result{}, err
		}
		defer func() { _ = store.Close() }()
		binding := history.Binding{Workspace: cwd, Endpoint: cfg.Endpoint, Upstream: cfg.Upstream, Model: cfg.Model}
		pending, err := accept(ctx, store, binding, d, prompt, diagnostics)
		if err != nil {
			return inference.Result{}, err
		}
		defer func() { _ = pending.Close() }()
		rec := newRecorder(store, pending, ws)
		result, runErr := inference.RunDurable(ctx, cfg, prompt, rec.observe(obs), inference.Durable{
			RunID: pending.RunID, Prior: priorTurns(pending.Prior), MaxContextBytes: d.maxContext,
			Access: access, Call: call, Recorder: rec,
		})
		if store.Failed() {
			// The store refuses every later write: leave the run unfinished.
			rec.reportUnconfirmed(diagnostics)
			return result, errStoreFailed
		}
		outcome := string(result.Outcome)
		if runErr != nil {
			outcome = "failed"
		}
		// Even an interrupted turn needs a terminal record before release.
		finish, cancel := bounded(ctx)
		defer cancel()
		if err := pending.Finish(finish, result.Text, outcome); err != nil {
			return result, fmt.Errorf("could not confirm saved response; inspect history before retrying: %w", err)
		}
		hit("after-terminal")
		return result, runErr
	}
}

// accept recovers the store's dead runs, then accepts the turn and reports
// what it continues. Nothing is sent before it returns.
func accept(ctx context.Context, store *history.Store, b history.Binding, d durable, prompt string, diagnostics io.Writer) (*history.Pending, error) {
	if err := recoverRuns(ctx, store, diagnostics); err != nil {
		return nil, err
	}
	hit("before-input")
	pending, err := store.Begin(ctx, b, d.conversation, prompt, history.Options{
		Grant:         history.Grant{Mode: string(d.access), Granter: granter()},
		Retain:        d.retain,
		ClientRequest: d.requestID,
		Check: func(prior []history.Turn) error {
			return inference.CheckContext(d.maxContext, priorTurns(prior), prompt)
		},
	})
	if err != nil {
		return nil, beginError(err, d.conversation)
	}
	_, _ = fmt.Fprintf(diagnostics, "conversation=%s run=%s\n", pending.ID, pending.RunID)
	hit("after-input")
	if pending.FollowsRunID != "" {
		_, _ = fmt.Fprintf(diagnostics, "follows=%s\n", pending.FollowsRunID)
	}
	for _, r := range pending.Recovered {
		reportRecovery(diagnostics, r)
	}
	for _, u := range pending.Unknown {
		_, _ = fmt.Fprintf(diagnostics, "callosum: earlier run %s operation %s tool=%s effect=unknown; it may have taken effect, verify before retrying\n", u.RunID, u.OperationID, u.Tool)
	}
	return pending, nil
}

// recoverRuns records a recovery decision for every dead unfinished run in
// the store and reports each one, and each run that cannot be read. It
// never resumes anything.
func recoverRuns(ctx context.Context, store *history.Store, diagnostics io.Writer) error {
	recovered, failed, err := store.Recover(ctx)
	for _, r := range recovered {
		reportRecovery(diagnostics, r)
	}
	for _, f := range failed {
		_, _ = fmt.Fprintf(diagnostics, "callosum: cannot recover earlier run %s: %s\n", f.RunID, f.Reason)
	}
	return err
}

func reportRecovery(w io.Writer, r history.Recovery) {
	_, _ = fmt.Fprintf(w, "callosum: recovered earlier run %s in conversation %s as %s: confirmed %d, unknown %d, not started %d; nothing was resumed\n",
		r.RunID, r.ConversationID, r.Disposition, r.Confirmed, r.Unknown, r.NotStarted)
	for _, c := range r.Calls {
		what := fmt.Sprintf("callosum:   call %d tool=%s", c.Position, c.Tool)
		if c.OperationID != "" {
			what += " operation " + c.OperationID
		}
		if c.Path != "" {
			what += fmt.Sprintf(" path=%q", c.Path)
		}
		switch c.State {
		case history.CallUnknown:
			_, _ = fmt.Fprintln(w, what+" effect=unknown: it may have taken effect; it will not be retried")
		default:
			_, _ = fmt.Fprintln(w, what+" not started: it will not be started")
		}
	}
}

// beginError explains why a turn was not accepted. Nothing was sent.
func beginError(err error, conversation string) error {
	if dup, ok := errors.AsType[*history.DuplicateError](err); ok {
		code := 1
		if dup.Outcome == "completed" {
			code = 0
		}
		return &exitError{code: code, msg: fmt.Sprintf("request ID was already accepted as run %s in conversation %s (outcome %s); nothing was sent",
			dup.RunID, dup.ConversationID, dup.Outcome)}
	}
	if re, ok := errors.AsType[*history.RunError](err); ok {
		return &exitError{code: 1, msg: fmt.Sprintf("cannot continue conversation %s: earlier run %s: %s; nothing was sent", conversation, re.RunID, re.Reason)}
	}
	if le, ok := errors.AsType[*inference.LimitError](err); ok {
		return &exitError{code: 1, msg: fmt.Sprintf("cannot continue conversation %s: %s, or raise --max-context-bytes (at most %d); nothing was sent",
			conversation, le.Error(), inference.MaxContextBytes)}
	}
	if ie, ok := errors.AsType[*inference.InputError](err); ok {
		// Raised while rebuilding the context: a record problem, not user input.
		return &exitError{code: 1, msg: fmt.Sprintf("cannot rebuild conversation %s: %s; nothing was sent", conversation, ie.Message)}
	}
	return err
}

// priorTurns converts recorded turns to the earlier turns of a run.
func priorTurns(turns []history.Turn) []inference.Turn {
	out := make([]inference.Turn, len(turns))
	for i, t := range turns {
		turn := inference.Turn{Prompt: t.Prompt, Answer: t.Answer, Outcome: t.Outcome, Retained: t.Retained}
		for _, r := range t.Replies {
			reply := inference.PriorReply{Text: r.Text, Aborted: r.Aborted}
			for _, c := range r.Calls {
				call := inference.PriorCall{
					CallID: c.CallID, Name: c.Name, Tool: c.Tool, Arguments: c.Arguments,
					State: inference.CallState(c.State), Detail: callDetail(c),
				}
				if c.Result != nil {
					call.Result = &inference.PriorResult{Content: c.Result.Content, IsError: c.Result.IsError}
				}
				reply.Calls = append(reply.Calls, call)
			}
			turn.Replies = append(turn.Replies, reply)
		}
		out[i] = turn
	}
	return out
}

// callDetail is safe metadata about a recorded call for a summary: a
// changed path, a shell status or a refusal. It holds no payloads.
func callDetail(c history.Call) string {
	switch {
	case c.Path != "":
		return fmt.Sprintf("changed %q", c.Path)
	case c.ExitCode != nil:
		return fmt.Sprintf("exit_code=%d, workspace effects untracked", *c.ExitCode)
	case c.ShellStatus != "":
		return "shell_status=" + c.ShellStatus + ", workspace effects untracked"
	case c.State == history.CallRefused && c.Outcome != "":
		return "outcome=" + c.Outcome
	}
	return ""
}

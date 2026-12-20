package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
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
	var b strings.Builder
	for _, turn := range turns {
		_, _ = fmt.Fprintf(&b, "user: %s\n", turn.Prompt)
		for _, s := range turn.Steering {
			_, _ = fmt.Fprintf(&b, "steer [%s]: %s\n", s.State, s.Content)
		}
		_, _ = fmt.Fprintf(&b, "assistant [%s]: %s\n", turn.Outcome, turn.Answer)
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return 1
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
	sideOf       string // the live run a side run is started during, or blank
	sideKind     string // history.SideQuestion or history.SideFollowUp with sideOf
	access       inference.Access
	retain       bool
	requestID    string
	maxContext   int
	guidance     string // project guidance the run sends; set only with a tool grant
}

// errStoreFailed ends a run whose work history could not be saved.
var errStoreFailed = errors.New("work history could not be saved; the run stopped and stays unfinished until the next durable prompt recovers it as interrupted")

// savedInvocation runs a durable turn. A run with a tool flag is the root
// of a delegation tree; when it completes while descendants are still
// working, it sets *drain to keep the process alive for them after the
// answer and report were shown.
func savedInvocation(d durable, diagnostics io.Writer, drain *func(context.Context)) invocation {
	return func(ctx context.Context, cfg inference.Config, prompt string, obs inference.Observer) (inference.Result, error) {
		if err := inference.Validate(ctx, cfg, prompt); err != nil {
			return inference.Result{}, err
		}
		// Closed on return, or after the drain when it is handed over.
		var res resources
		defer res.close()
		access := d.access
		ws, call, err := openTools(access)
		if err != nil {
			return inference.Result{}, err
		}
		if ws != nil {
			res.add(func() { _ = ws.Close() })
			d.guidance = projectGuidance(ws, diagnostics)
		}
		store, cwd, err := openHistory(ctx)
		if err != nil && d.conversation != "" {
			return inference.Result{}, &exitError{code: 1, msg: fmt.Sprintf("cannot continue conversation %s: %v; nothing was sent", d.conversation, err)}
		}
		if err != nil {
			return inference.Result{}, err
		}
		res.add(func() { _ = store.Close() })
		policy := rootPolicy(ctx, access)
		binding := history.Binding{Workspace: cwd, Endpoint: cfg.Endpoint, Upstream: cfg.Upstream, Model: cfg.Model}
		pending, err := accept(ctx, store, binding, d, prompt, policy, diagnostics)
		if err != nil {
			return inference.Result{}, err
		}
		res.add(func() { _ = pending.Close() })
		rec := newRecorder(store, pending, ws)
		in := inference.Durable{
			RunID: pending.RunID, Prior: priorTurns(pending.Prior), MaxContextBytes: d.maxContext,
			Access: access, Call: call, Recorder: rec, Snapshot: pending.Snapshot, Inbox: rec, Guidance: d.guidance,
		}
		var tr *tree
		var root *node
		if policy != nil {
			var cancelRun context.CancelFunc
			ctx, cancelRun = context.WithCancel(ctx)
			defer cancelRun()
			tr, root = startTree(ctx, cancelRun, store, cfg, diagnostics, d.maxContext, rec, &in)
		}
		result, runErr := inference.RunDurable(ctx, cfg, prompt, rec.observe(obs), in)
		if store.Failed() {
			// The store refuses every later write: leave every run unfinished.
			tr.shutdown()
			rec.reportUnconfirmed(diagnostics)
			return result, errStoreFailed
		}
		outcome := string(result.Outcome)
		if runErr != nil {
			outcome = "failed"
		}
		tr.rootReturned(root, outcome)
		// Even an interrupted turn needs a terminal record before release.
		finish, cancel := bounded(ctx)
		defer cancel()
		if err := pending.Finish(finish, result.Text, outcome); err != nil {
			tr.shutdown()
			return result, fmt.Errorf("could not confirm saved response; inspect history before retrying: %w", err)
		}
		hit("after-terminal")
		if tr.outlives(outcome) {
			release := res.handOff()
			*drain = func(ctx context.Context) {
				tr.drain(ctx, root)
				release()
			}
		}
		return result, runErr
	}
}

// rootPolicy returns the delegation rules of a new run with access, or
// nil. A tool flag makes the run a delegation root (no flag or approval
// enables delegation itself); a run without tools is unchanged.
func rootPolicy(ctx context.Context, access inference.Access) *history.Policy {
	deadline, ok := ctx.Deadline()
	if access == inference.AccessNone || !ok {
		return nil
	}
	return newPolicy(deadline, time.Now)
}

// startTree makes the accepted run of rec the root of a delegation tree
// that runs under ctx until cancel, and offers it delegation through in.
func startTree(ctx context.Context, cancel context.CancelFunc, store *history.Store, cfg inference.Config, diagnostics io.Writer,
	maxContext int, rec *recorder, in *inference.Durable,
) (*tree, *node) {
	deadline, _ := ctx.Deadline()
	tr := newTree(store, cfg, diagnostics, deadline, maxContext)
	root := tr.root(rec.pending, ctx, cancel)
	rec.tree, rec.node = tr, root
	in.Delegation = tr.delegation(root)
	return tr, root
}

// openTools opens the current workspace with the tools access grants, or
// returns nil for a run without tools.
func openTools(access inference.Access) (*localtools.Workspace, toolCall, error) {
	if access == inference.AccessNone {
		return nil, nil, nil
	}
	ws, err := openWorkspace(access)
	if err != nil {
		return nil, nil, err
	}
	call := ws.Call
	if wrapCall != nil {
		call = wrapCall(call)
	}
	return ws, call, nil
}

// resources are closed in reverse order when an invocation returns, or
// later by whoever they were handed off to.
type resources struct {
	closers []func()
	handed  bool
}

func (r *resources) add(f func()) { r.closers = append(r.closers, f) }

// close closes the resources unless they were handed off.
func (r *resources) close() {
	if !r.handed {
		r.closeAll()
	}
}

// handOff keeps close from closing them and returns what closes them.
func (r *resources) handOff() func() {
	r.handed = true
	return r.closeAll
}

func (r *resources) closeAll() {
	for i := len(r.closers) - 1; i >= 0; i-- {
		r.closers[i]()
	}
}

// accept recovers the store's dead runs, then accepts the turn and reports
// what it continues. A message to a conversation whose latest run is live
// becomes a contextual follow-up. Nothing is sent before it returns.
func accept(ctx context.Context, store *history.Store, b history.Binding, d durable, prompt string, policy *history.Policy, diagnostics io.Writer) (*history.Pending, error) {
	if err := recoverRuns(ctx, store, diagnostics); err != nil {
		return nil, err
	}
	conversation := d.conversation
	if conversation != "" {
		// Errors are reported by Begin, which resolves the conversation again.
		if live, err := store.LiveRun(ctx, b.Workspace, conversation); err == nil && live != "" {
			if d.access != inference.AccessNone || d.retain {
				return nil, &exitError{code: 1, msg: fmt.Sprintf("conversation %s is working in run %s, so this message is a follow-up, which offers no tools and retains nothing: "+
					"drop the tool and --retain-context flags, or change the work with: callosum steer %s \"message\"; nothing was sent", conversation, live, live)}
			}
			d.conversation, d.sideOf, d.sideKind = "", live, history.SideFollowUp
		}
	}
	hit("before-input")
	pending, err := store.Begin(ctx, b, d.conversation, prompt, history.Options{
		Grant:         history.Grant{Mode: string(d.access), Granter: granter()},
		Retain:        d.retain,
		ClientRequest: d.requestID,
		Check: func(prior []history.Turn, snapshot string) error {
			return inference.CheckRunContext(d.maxContext, priorTurns(prior), snapshot, d.guidance, prompt)
		},
		SideOf:     d.sideOf,
		SideKind:   d.sideKind,
		Delegation: policy,
	})
	if err != nil {
		return nil, beginError(err, d)
	}
	_, _ = fmt.Fprintf(diagnostics, "conversation=%s run=%s\n", pending.ID, pending.RunID)
	hit("after-input")
	if pending.SideOf != "" {
		_, _ = fmt.Fprintf(diagnostics, "side_of=%s side_kind=%s\n", pending.SideOf, pending.SideKind)
	}
	if pending.SideKind == history.SideFollowUp {
		_, _ = fmt.Fprintf(diagnostics, "callosum: conversation %s is working in run %s; this follow-up is answered separately from a snapshot of it, "+
			"and that run is unchanged (to change it: callosum steer %s \"message\")\n", conversation, pending.SideOf, pending.SideOf)
	}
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
func beginError(err error, d durable) error {
	conversation := d.conversation
	if dup, ok := errors.AsType[*history.DuplicateError](err); ok {
		code := 1
		if dup.Outcome == "completed" {
			code = 0
		}
		return &exitError{code: code, msg: fmt.Sprintf("request ID was already accepted as run %s in conversation %s (outcome %s); nothing was sent",
			dup.RunID, dup.ConversationID, dup.Outcome)}
	}
	if d.sideKind == history.SideFollowUp {
		return &exitError{code: 1, msg: fmt.Sprintf("cannot follow up during run %s: %v; nothing was sent", d.sideOf, err)}
	}
	if d.sideOf != "" {
		return &exitError{code: 1, msg: fmt.Sprintf("cannot ask during run %s: %v; nothing was sent", d.sideOf, err)}
	}
	if re, ok := errors.AsType[*history.RunError](err); ok {
		return &exitError{code: 1, msg: fmt.Sprintf("cannot continue conversation %s: earlier run %s: %s; nothing was sent", conversation, re.RunID, re.Reason)}
	}
	if le, ok := errors.AsType[*inference.LimitError](err); ok {
		what := "cannot continue conversation " + conversation
		if conversation == "" {
			what = "cannot start a conversation"
		}
		if d.guidance != "" {
			what += fmt.Sprintf(" (the context includes %d bytes of project guidance from %s)", len(d.guidance), localtools.GuidanceFile)
		}
		return &exitError{code: 1, msg: fmt.Sprintf("%s: %s, or raise --max-context-bytes (at most %d); nothing was sent",
			what, le.Error(), inference.MaxContextBytes)}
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
		turn := inference.Turn{Prompt: t.Prompt, Answer: t.Answer, Outcome: t.Outcome, Retained: t.Retained, Snapshot: t.Snapshot}
		reply := map[string]int{}
		for j, r := range t.Replies {
			reply[r.RequestID] = j
		}
		// Delivered steering is sent again where it was sent; undelivered
		// steering never is.
		for _, s := range t.Steering {
			if s.State != history.SteeringDelivered {
				continue
			}
			before, ok := reply[s.RequestID]
			if !ok {
				before = len(t.Replies)
			}
			turn.Steering = append(turn.Steering, inference.PriorSteering{ID: s.ID, Text: s.Content, Before: before})
		}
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

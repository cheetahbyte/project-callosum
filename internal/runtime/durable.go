package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// runDurable runs a saved turn. A run with a tool grant is the root of a
// delegation tree; when it completes while descendants are still working,
// runDurable emits EventDraining and waits for them.
func (rt *Runtime) runDurable(ctx context.Context, req Request, limited bool, emit func(Event)) (inference.Result, error) {
	cfg, prompt := req.Model, req.Prompt
	if err := inference.Validate(ctx, cfg, prompt); err != nil {
		return inference.Result{}, err
	}
	access := req.Access
	ws, call, err := rt.openTools(access)
	if err != nil {
		return inference.Result{}, err
	}
	var guidance string
	if ws != nil {
		defer func() { _ = ws.Close() }()
		guidance = projectGuidance(ws, emit)
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return inference.Result{}, openError(req, err)
	}
	defer func() { _ = store.Close() }()
	policy := rt.rootPolicy(ctx, access)
	binding := history.Binding{Workspace: workspace, Endpoint: cfg.Endpoint, Upstream: cfg.Upstream, Model: cfg.Model}
	pending, err := rt.accept(ctx, store, binding, admission{Request: req, limited: limited, guidance: guidance}, policy, emit)
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { _ = pending.Close() }()
	rec := rt.newRecorder(store, pending, ws)
	in := inference.Durable{
		RunID: pending.RunID, Prior: priorTurns(pending.Prior), MaxContextBytes: req.MaxContextBytes,
		Access: access, Call: call, Recorder: rec, Snapshot: pending.Snapshot, Inbox: rec, Guidance: guidance,
	}
	var tr *tree
	var root *node
	runCtx := ctx
	if policy != nil {
		var cancelRun context.CancelFunc
		runCtx, cancelRun = context.WithCancel(ctx)
		defer cancelRun()
		tr, root = rt.startTree(runCtx, cancelRun, store, cfg, emit, req.MaxContextBytes, rec, &in)
	}
	progress := func(e inference.Event) { emit(Event{Kind: EventProgress, RunID: pending.RunID, Progress: e}) }
	result, runErr := inference.RunDurable(runCtx, cfg, prompt, rec.observe(progress), in)
	if store.Failed() {
		// The store refuses every later write: leave every run unfinished.
		tr.shutdown()
		rec.reportUnconfirmed(emit)
		return result, ErrStoreFailed
	}
	outcome := string(result.Outcome)
	if runErr != nil {
		outcome = "failed"
	}
	tr.rootReturned(root, outcome)
	// Even an interrupted turn needs a terminal record before release.
	finish, cancel := rt.bounded(runCtx)
	defer cancel()
	if err := pending.Finish(finish, result.Text, outcome); err != nil {
		tr.shutdown()
		return result, fmt.Errorf("could not confirm saved response; inspect history before retrying: %w", err)
	}
	rt.hit("after-terminal")
	if tr.outlives(outcome) {
		// The root's committed outcome is final; only its descendants go on.
		final := result
		emit(Event{Kind: EventDraining, RunID: pending.RunID, Result: &final, Outstanding: tr.outstanding()})
		tr.drain(ctx, root)
	}
	return result, runErr
}

// admission is a request with what the runtime derived for admitting it.
type admission struct {
	Request
	limited  bool   // the client set a budget
	guidance string // project guidance the run sends; set only with a tool grant
	sideOf   string // the live run a side run is started during, or blank
	sideKind string // history.SideQuestion or history.SideFollowUp with sideOf
}

// openError explains why the history for req could not be opened.
func openError(req Request, err error) error {
	if req.Conversation != "" || req.HandoffOf != "" {
		return &RefusalError{Reason: RefusedUnavailable, Conversation: req.Conversation, HandoffOf: req.HandoffOf, Err: err}
	}
	return err
}

// rootPolicy returns the delegation rules of a new run with access, or
// nil. A tool grant makes the run a delegation root (nothing else enables
// or approves delegation); a run without tools is unchanged.
func (rt *Runtime) rootPolicy(ctx context.Context, access inference.Access) *history.Policy {
	deadline, ok := ctx.Deadline()
	if access == inference.AccessNone || !ok {
		return nil
	}
	return newPolicy(deadline, time.Now, rt.treeRequests())
}

// startTree makes the accepted run of rec the root of a delegation tree
// that runs under ctx until cancel, and offers it delegation through in.
func (rt *Runtime) startTree(ctx context.Context, cancel context.CancelFunc, store *history.Store, cfg inference.Config, emit func(Event),
	maxContext int, rec *recorder, in *inference.Durable,
) (*tree, *node) {
	deadline, _ := ctx.Deadline()
	tr := rt.newTree(store, cfg, emit, deadline, maxContext)
	root := tr.root(rec.pending, ctx, cancel)
	rec.tree, rec.node = tr, root
	in.Delegation = tr.delegation(root)
	return tr, root
}

// accept recovers the store's dead runs, then accepts the turn and emits
// what it continues. A message to a conversation whose latest run is live
// becomes a contextual follow-up. Nothing is sent before it returns.
func (rt *Runtime) accept(ctx context.Context, store *history.Store, b history.Binding, d admission, policy *history.Policy, emit func(Event)) (*history.Pending, error) {
	if err := recoverRuns(ctx, store, emit); err != nil {
		return nil, err
	}
	if d.AskDuring != "" {
		d.sideOf, d.sideKind = d.AskDuring, history.SideQuestion
	}
	if d.HandoffOf != "" {
		// Errors are reported by Begin, which resolves the conversation again
		// and refuses a live one under its lock.
		if live, err := store.LiveRun(ctx, b.Workspace, d.HandoffOf); err == nil && live != "" {
			return nil, &RefusalError{Reason: RefusedHandoffLive, HandoffOf: d.HandoffOf, RunID: live}
		}
	}
	conversation := d.Conversation // a follow-up clears it from d
	if conversation != "" {
		var err error
		if d, err = followUpOfLiveRun(ctx, store, b, d); err != nil {
			return nil, err
		}
	}
	rt.hit("before-input")
	pending, err := store.Begin(ctx, b, d.Conversation, d.Prompt, history.Options{
		Grant:         history.Grant{Mode: string(d.Access), Granter: rt.opt.Granter},
		Retain:        d.Retain,
		ClientRequest: d.RequestID,
		Check: func(prior []history.Turn, snapshot string) error {
			return inference.CheckRunContext(d.MaxContextBytes, priorTurns(prior), snapshot, d.guidance, d.Prompt)
		},
		SideOf:     d.sideOf,
		SideKind:   d.sideKind,
		Delegation: policy,
		HandoffOf:  d.HandoffOf,
	})
	if err != nil {
		return nil, beginError(err, d)
	}
	accepted := &Accepted{
		ConversationID: pending.ID, RunID: pending.RunID, SideOf: pending.SideOf, SideKind: pending.SideKind,
		FollowsRunID: pending.FollowsRunID,
	}
	if pending.HandoffOf != "" {
		accepted.HandoffOf, accepted.RecordBytes = pending.HandoffOf, len(pending.Snapshot)
	}
	if pending.SideKind == history.SideFollowUp {
		accepted.FollowUpOf = conversation
	}
	emit(Event{Kind: EventAccepted, RunID: pending.RunID, Accepted: accepted})
	rt.hit("after-input")
	for _, r := range pending.Recovered {
		emit(Event{Kind: EventRecovered, RunID: r.RunID, Recovery: &r})
	}
	for _, u := range pending.Unknown {
		emit(Event{Kind: EventUnknownEffect, RunID: u.RunID, Operation: &Operation{RunID: u.RunID, OperationID: u.OperationID, Tool: u.Tool}})
	}
	return pending, nil
}

// followUpOfLiveRun turns d into a contextual follow-up when the latest
// run of its conversation is live, and refuses options a follow-up cannot
// take. With FollowUpDuring, it refuses unless that run is the live one.
func followUpOfLiveRun(ctx context.Context, store *history.Store, b history.Binding, d admission) (admission, error) {
	conversation := d.Conversation
	// Other errors are reported by Begin, which resolves the conversation again.
	live, err := store.LiveRun(ctx, b.Workspace, conversation)
	if pinned := d.FollowUpDuring; pinned != "" && (err != nil || live != pinned) {
		why := fmt.Errorf("it is no longer the active run of conversation %s", conversation)
		if err != nil {
			why = fmt.Errorf("cannot check the active run of conversation %s: %w", conversation, err)
		}
		return d, &RefusalError{Reason: RefusedFollowUp, RunID: pinned, Err: why}
	}
	if err == nil && live != "" {
		if d.Access != inference.AccessNone || d.Retain || d.limited {
			return d, &RefusalError{Reason: RefusedFollowUpOptions, Conversation: conversation, RunID: live}
		}
		d.Conversation, d.sideOf, d.sideKind = "", live, history.SideFollowUp
	}
	return d, nil
}

// recoverRuns records a recovery decision for every dead unfinished run in
// the store and emits each one, and each run that cannot be read. It never
// resumes anything.
func recoverRuns(ctx context.Context, store *history.Store, emit func(Event)) error {
	recovered, failed, err := store.Recover(ctx)
	for _, r := range recovered {
		emit(Event{Kind: EventRecovered, RunID: r.RunID, Recovery: &r})
	}
	for _, f := range failed {
		emit(Event{Kind: EventRecoveryFailed, RunID: f.RunID, Reason: f.Reason})
	}
	return err
}

// beginError classifies why a turn was not accepted. Nothing was sent.
func beginError(err error, d admission) error {
	if dup, ok := errors.AsType[*history.DuplicateError](err); ok {
		return &RefusalError{Reason: RefusedDuplicate, RunID: dup.RunID, ConversationID: dup.ConversationID, Outcome: dup.Outcome, Err: err}
	}
	if d.HandoffOf != "" {
		return handoffError(err, d)
	}
	if d.sideKind == history.SideFollowUp {
		return &RefusalError{Reason: RefusedFollowUp, RunID: d.sideOf, Err: err}
	}
	if d.sideOf != "" {
		return &RefusalError{Reason: RefusedAsk, RunID: d.sideOf, Err: err}
	}
	if re, ok := errors.AsType[*history.RunError](err); ok {
		return &RefusalError{Reason: RefusedEarlierRun, Conversation: d.Conversation, RunID: re.RunID, Detail: re.Reason, Err: err}
	}
	if le, ok := errors.AsType[*inference.LimitError](err); ok {
		return &RefusalError{Reason: RefusedContext, Conversation: d.Conversation, Limit: le, GuidanceBytes: len(d.guidance), Err: err}
	}
	if ie, ok := errors.AsType[*inference.InputError](err); ok {
		// Raised while rebuilding the context: a record problem, not user input.
		return &RefusalError{Reason: RefusedRecord, Conversation: d.Conversation, Detail: ie.Message, Err: errors.New(ie.Message)}
	}
	return err
}

// handoffError classifies why a handoff was not accepted. Nothing was sent.
func handoffError(err error, d admission) error {
	r := &RefusalError{Reason: RefusedHandoff, HandoffOf: d.HandoffOf, PromptBytes: len(d.Prompt), Err: err}
	he, isHandoff := errors.AsType[*history.HandoffError](err)
	le, isLimit := errors.AsType[*inference.LimitError](err)
	re, isRun := errors.AsType[*history.RunError](err)
	ie, isInput := errors.AsType[*inference.InputError](err)
	switch {
	case isHandoff && isLimit:
		sizes := he.Sizes
		r.Handoff, r.Limit = &sizes, le
		// A handoff sends only the record, new prompt and optional labeled system prompt.
		r.GuidanceBytes = max(le.Size-sizes.Record-len(d.Prompt), 0)
	case isRun:
		r.RunID, r.Detail = re.RunID, re.Reason
	case isInput:
		r.Detail = ie.Message
	case errors.Is(err, history.ErrHandoffLive), errors.Is(err, history.ErrHandoffDelegating):
		r.Settling = true
	}
	return r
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
					State: inference.CallState(c.State), Detail: c.Detail(),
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

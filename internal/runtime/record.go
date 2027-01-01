package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

type recorder struct {
	rt          *Runtime
	store       *history.Store
	pending     *history.Pending
	ws          *localtools.Workspace
	ops         map[string]mutation
	unconfirmed []history.UnknownOperation
	tree        *tree
	node        *node
	requests    int
}

type mutation struct {
	path   string
	before *history.Digest
	known  bool
}

func (rt *Runtime) newRecorder(s *history.Store, p *history.Pending, ws *localtools.Workspace) *recorder {
	return &recorder{rt: rt, store: s, pending: p, ws: ws, ops: map[string]mutation{}}
}

func (r *recorder) reportUnconfirmed(emit func(Event)) {
	for _, o := range r.unconfirmed {
		emit(Event{Kind: EventUnconfirmed, RunID: r.pending.RunID, Operation: &Operation{RunID: r.pending.RunID, OperationID: o.OperationID, Tool: o.Tool}})
	}
}

func (r *recorder) observe(next inference.Observer) inference.Observer {
	return func(e inference.Event) {
		if e.Kind == inference.EventState && e.State == inference.StateStopping && !r.store.Failed() {
			ctx, cancel := r.rt.bounded(context.Background())
			err := r.pending.Cancel(ctx)
			cancel()
			if err == nil {
				r.rt.hit("stopping")
			}
			if r.tree != nil {
				r.tree.stop(r.node)
			}
		}
		if next != nil {
			next(e)
		}
	}
}

func (r *recorder) BeginRequest(ctx context.Context, s inference.RequestStart) error {
	ctx, cancel := r.rt.bounded(ctx)
	defer cancel()
	masks := make([]history.Mask, len(s.Masked))
	for i, m := range s.Masked {
		masks[i] = history.Mask{OperationID: m.Handle, Bytes: m.Bytes}
	}
	err := r.pending.BeginRequestMasked(ctx, s.RequestID, s.Number, s.Steering, s.Notices, masks)
	if err == nil {
		r.requests++
	}
	if errors.Is(err, history.ErrLimit) {
		return fmt.Errorf("%w", inference.ErrLimit)
	}
	return err
}

func (r *recorder) Pending(ctx context.Context) ([]inference.Steer, []inference.Notice, error) {
	ctx, cancel := r.rt.bounded(ctx)
	defer cancel()
	pending, err := r.pending.PendingSteering(ctx)
	if err != nil || r.tree == nil {
		return steers(pending), nil, err
	}
	notices, err := r.pending.PendingNotices(ctx)
	return steers(pending), inferenceNotices(notices), err
}

func (r *recorder) Close(ctx context.Context, force bool) (inference.Closing, error) {
	ctx, cancel := r.rt.bounded(ctx)
	defer cancel()
	if r.tree == nil {
		pending, err := r.pending.CloseAcceptance(ctx)
		if err == nil && len(pending) == 0 {
			r.rt.hit("after-close")
		}
		return inference.Closing{Steering: steers(pending), Closed: err == nil && len(pending) == 0}, err
	}
	c, err := r.pending.CloseVerdict(ctx, force)
	if err != nil {
		return inference.Closing{}, err
	}
	if c.Closed {
		r.rt.hit("after-close")
	}
	return inference.Closing{Steering: steers(c.Steering), Notices: inferenceNotices(c.Notices), Outstanding: c.Outstanding, Closed: c.Closed}, nil
}

func inferenceNotices(notices []history.Notice) []inference.Notice {
	if len(notices) == 0 {
		return nil
	}
	out := make([]inference.Notice, len(notices))
	for i, n := range notices {
		out[i] = inference.Notice{ChildRunID: n.ChildRunID, CallID: n.CallID, Outcome: n.Outcome, Summary: n.Summary, Superseded: n.Superseded}
	}
	return out
}

func steers(pending []history.Steering) []inference.Steer {
	out := make([]inference.Steer, len(pending))
	for i, s := range pending {
		out[i] = inference.Steer{ID: s.ID, Text: s.Content, Notification: s.Notification}
	}
	return out
}

func (r *recorder) FinishRequest(ctx context.Context, e inference.RequestEnd) error {
	ctx, cancel := r.rt.bounded(ctx)
	defer cancel()
	var u history.Usage
	if e.Usage != nil {
		in, out, read, write := int64(e.Usage.Input), int64(e.Usage.Output), int64(e.Usage.CacheRead), int64(e.Usage.CacheWrite)
		u = history.Usage{Input: &in, Output: &out, CacheRead: &read, CacheWrite: &write}
	}
	var reply *history.ReplyRecord
	if e.Reply != nil {
		reply = &history.ReplyRecord{Text: e.Reply.Text, Aborted: e.Reply.Aborted}
		for _, c := range e.Reply.Calls {
			reply.Calls = append(reply.Calls, history.ReplyCall{
				Position: c.Position, CallID: c.CallID, Tool: c.Tool, Name: c.Name, Arguments: c.Arguments,
			})
		}
	}
	err := r.pending.FinishRequest(ctx, e.RequestID, history.RequestResult{
		Outcome: string(e.Outcome), Upstream: string(e.Upstream), FinishReason: e.FinishReason, Usage: u, Reply: reply,
	})
	if err == nil && reply != nil {
		r.rt.hit("after-reply")
	}
	return err
}

func (r *recorder) BeginOperation(ctx context.Context, o inference.OperationIntent) error {
	intent := history.Intent{
		ID: o.OperationID, Parent: o.Parent, RequestID: o.RequestID, CallID: o.CallID, Tool: o.Name, Action: o.Action, Decision: string(o.Decision),
		Position: o.Position, ArgsSHA256: o.ArgsSHA256,
	}
	if o.Decision == inference.DecisionAllowed && o.Path != "" && r.ws != nil {
		m := mutation{path: o.Path}
		m.before, m.known = r.digest(o.Path)
		intent.Before = m.before
		r.ops[o.OperationID] = m
	}
	ctx, cancel := r.rt.bounded(ctx)
	defer cancel()
	err := r.pending.BeginOperation(ctx, intent)
	if errors.Is(err, history.ErrSteered) {
		delete(r.ops, o.OperationID)
		return fmt.Errorf("%w", inference.ErrSteered)
	}
	if err == nil {
		r.rt.hit("after-intent")
	}
	return err
}

func (r *recorder) FinishOperation(ctx context.Context, e inference.OperationEnd) error {
	st := r.settle(e)
	delete(r.ops, e.OperationID)
	ctx, cancel := r.rt.bounded(ctx)
	defer cancel()
	r.rt.hit("before-confirmation")
	err := r.pending.FinishOperation(ctx, e.OperationID, st)
	if err != nil {
		r.unconfirmed = append(r.unconfirmed, history.UnknownOperation{OperationID: e.OperationID, Tool: e.Name})
		return err
	}
	r.rt.hit("after-confirmation")
	return nil
}

func (r *recorder) settle(e inference.OperationEnd) history.Settlement {
	st := history.Settlement{Outcome: string(e.Outcome), Effect: "none", Result: &history.Result{Content: e.Result, IsError: e.IsError}}
	switch {
	case e.Decision != inference.DecisionAllowed:
	case !e.Dispatched:
		st.Outcome, st.Result = string(inference.ToolCancelled), nil
	case e.Effect != "":
		st.Effect = e.Effect
		st.ConfirmedRemoteEdit = e.Name == "computer_edit" && e.Effect == inference.EffectConfirmed
	case e.Name == "attach_file":
	case e.Outcome == inference.ToolCancelled:
		st.Effect = "unknown"
	case e.Name == "shell":
		st.Effect, st.ShellStatus, st.ExitCode = "untracked", e.ShellStatus, e.ExitCode
	case e.Name == inference.StartCommandName || e.Name == inference.StopCommandName:
		st.Effect = "untracked"
	case e.Name == "write" || e.Name == "edit":
		st.Effect, st.Change = r.change(e)
	}
	return st
}

func (r *recorder) change(e inference.OperationEnd) (string, *history.Change) {
	m, ok := r.ops[e.OperationID]
	if !ok || !m.known {
		return "unknown", nil
	}
	after, known := r.digest(m.path)
	switch {
	case !known:
		return "unknown", nil
	case e.Outcome == inference.ToolOK && e.ChangedPath == m.path && after != nil:
		return "confirmed", &history.Change{Path: m.path, Created: m.before == nil, Before: m.before, After: *after}
	case e.Outcome == inference.ToolError && sameDigest(m.before, after):
		return "none", nil
	}
	return "unknown", nil
}

func (r *recorder) digest(path string) (*history.Digest, bool) {
	sum, size, exists, err := r.ws.Digest(path)
	if err != nil {
		return nil, false
	}
	if !exists {
		return nil, true
	}
	return &history.Digest{SHA256: sum, Size: size}, true
}

func sameDigest(a, b *history.Digest) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type (
	Conversation    = history.Summary
	Turn            = history.Turn
	RunRecord       = history.RunRecord
	GrantRecord     = history.GrantRecord
	Entry           = history.Entry
	OperationRecord = history.OperationRecord
	Call            = history.Call
	ChildLink       = history.ChildLink
	PathChange      = history.PathChange
	Digest          = history.Digest
	SteerReceipt    = history.SteerReceipt
	Recovery        = history.Recovery
	HandoffSizes    = history.HandoffSizes
)

const (
	OutcomeUnfinished = history.OutcomeUnfinished
	CallUnknown       = history.CallUnknown
	SideQuestion      = history.SideQuestion
	SideFollowUp      = history.SideFollowUp
)

var (
	ErrRunNotFound     = history.ErrRunNotFound
	ErrRunAmbiguous    = history.ErrRunAmbiguous
	ErrNoWorkHistory   = history.ErrNoWorkHistory
	ErrRequestReused   = history.ErrRequestReused
	ErrRunNotActive    = history.ErrNotActive
	ErrRunFinishing    = history.ErrFinishing
	ErrSteeringInvalid = history.ErrInvalid
)

func (rt *Runtime) Workspace() (string, error) { return rt.canonicalWorkspace() }

func (rt *Runtime) Recover(ctx context.Context, observe func(Event)) error {
	store, _, err := rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return recoverRuns(ctx, store, serialized(observe))
}

var ErrStaleRevision = history.ErrStaleRevision

func (rt *Runtime) ConversationRevision(ctx context.Context, id string) (string, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.ConversationRevision(ctx, workspace, id)
}

func (rt *Runtime) ResolveConversation(ctx context.Context, id string) (string, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.Resolve(ctx, workspace, id)
}

var ErrConversationNotFound = history.ErrNotFound

func (rt *Runtime) Conversations(ctx context.Context) ([]Conversation, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.List(ctx, workspace)
}

func (rt *Runtime) Turns(ctx context.Context, id string) ([]Turn, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.Show(ctx, workspace, id)
}

type ContextView struct {
	ConversationID      string
	Bytes               int
	Limit               int
	Masked, MaskedBytes int
	Relief              inference.Relief
	Turns               []TurnContext
}

func savedContextLimit(model string, window int) int {
	return (inference.Config{Model: model, ContextWindow: window}).ContextBytes()
}

type TurnContext struct {
	Outcome  string
	Bytes    int
	Retained bool
	Unknown  int
	Masked   int
}

func (rt *Runtime) Context(ctx context.Context, id string, limit int) (ContextView, error) {
	if limit < 0 || limit > inference.MaxContextBytes {
		return ContextView{}, &inference.InputError{Field: "context", Message: "the context limit is outside the allowed range"}
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return ContextView{}, err
	}
	defer func() { _ = store.Close() }()
	conv, model, window, err := store.ContextTarget(ctx, workspace, id)
	if limit == 0 {
		limit = savedContextLimit(model, window)
	}
	var turns []history.Turn
	if err == nil {
		turns, err = store.ContextTurns(ctx, workspace, conv)
	}
	var sizes []inference.TurnSize
	var relief inference.Relief
	if err == nil {
		sizes, err = inference.MeasureContext(priorTurns(store, turns))
	}
	if err == nil {
		relief, err = inference.PlanRelief(limit, priorTurns(store, turns), "")
	}
	if err != nil {
		if ie, ok := errors.AsType[*inference.InputError](err); ok {
			err = errors.New(ie.Message)
		}
		return ContextView{}, err
	}
	view := ContextView{ConversationID: conv, Limit: limit, Relief: relief, Turns: make([]TurnContext, len(turns))}
	for i, t := range turns {
		s := sizes[i]
		view.Turns[i] = TurnContext{Outcome: t.Outcome, Bytes: s.Bytes, Retained: s.Retained, Unknown: unknownCalls(t), Masked: s.Masked}
		view.Bytes += s.Bytes
		view.Masked += s.Masked
		view.MaskedBytes += s.MaskedBytes
	}
	return view, nil
}

func unknownCalls(t history.Turn) int {
	n := 0
	for _, r := range t.Replies {
		for _, c := range r.Calls {
			if c.State == history.CallUnknown {
				n++
			}
		}
	}
	return n
}

func (rt *Runtime) RunRecord(ctx context.Context, runID string) (RunRecord, error) {
	store, _, err := rt.openHistory(ctx)
	if err != nil {
		return RunRecord{}, err
	}
	defer func() { _ = store.Close() }()
	return store.Inspect(ctx, runID)
}

func (rt *Runtime) Changes(ctx context.Context, path string) ([]PathChange, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	rel, err := workspacePath(workspace, path)
	if err != nil {
		return nil, err
	}
	return store.Changes(ctx, workspace, rel)
}

func workspacePath(workspace, arg string) (string, error) {
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(workspace, abs)
	}
	abs = filepath.Clean(abs)
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(dir, filepath.Base(abs))
	}
	rel, err := filepath.Rel(workspace, abs)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", ErrOutsideWorkspace
	}
	return filepath.ToSlash(rel), nil
}

func (rt *Runtime) Steer(ctx context.Context, runID, message, requestID string) (SteerReceipt, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return SteerReceipt{}, err
	}
	defer func() { _ = store.Close() }()
	if requestID == "" {
		requestID = rand.Text()
	}
	receipt, err := store.Steer(ctx, workspace, runID, message, requestID)
	if err == nil {
		rt.wakeRun(runID)
	}
	return receipt, err
}

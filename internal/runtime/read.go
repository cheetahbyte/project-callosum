package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// Records of saved work, as the history keeps them. They hold no tool
// arguments, results or file contents unless a run retained its context.
type (
	// Conversation summarizes a saved conversation.
	Conversation = history.Summary
	// Turn is one prompt of a conversation with its steering and answer.
	Turn = history.Turn
	// RunRecord is the work history of one run. Tools reports an agent
	// run (false: a text-only run). LegacyGrant is set only for a run
	// recorded before ADR 0011 removed grants; a later run has none.
	RunRecord = history.RunRecord
	// GrantRecord is a legacy grant, stored for a run recorded before ADR
	// 0011. It describes history only and enables nothing.
	GrantRecord = history.GrantRecord
	// Entry is a request, operation or change of a run record.
	Entry = history.Entry
	// OperationRecord is a tool operation of a run record. LegacyGrantID
	// names the legacy grant of a run recorded before ADR 0011, else empty;
	// such a run may also read decision and outcome "denied".
	OperationRecord = history.OperationRecord
	// Call is a tool call of a committed reply.
	Call = history.Call
	// ChildLink is a delegated child in its parent's run record.
	// LegacyMode is the legacy grant mode of a child recorded before ADR
	// 0011, else empty.
	ChildLink = history.ChildLink
	// PathChange is a recorded change of a workspace file.
	PathChange = history.PathChange
	// Digest identifies file content.
	Digest = history.Digest
	// SteerReceipt confirms recorded steering.
	SteerReceipt = history.SteerReceipt
	// Recovery is the recovery decision recorded for a dead run.
	Recovery = history.Recovery
	// HandoffSizes are the parts of a handoff record, in bytes.
	HandoffSizes = history.HandoffSizes
)

// Values of the records above.
const (
	OutcomeUnfinished = history.OutcomeUnfinished
	CallUnknown       = history.CallUnknown
	SideQuestion      = history.SideQuestion
	SideFollowUp      = history.SideFollowUp
)

// Errors of the reads and runs of saved work. Callers match them with
// errors.Is.
var (
	// ErrRunNotFound, ErrRunAmbiguous and ErrNoWorkHistory mean RunRecord
	// has no record for the ID.
	ErrRunNotFound   = history.ErrRunNotFound
	ErrRunAmbiguous  = history.ErrRunAmbiguous
	ErrNoWorkHistory = history.ErrNoWorkHistory
	// ErrRequestReused refuses a request whose request ID was already
	// accepted for other input. Nothing was recorded or sent.
	ErrRequestReused = history.ErrRequestReused
	// ErrRunNotActive and ErrRunFinishing refuse steering for a run that
	// ended, was recovered, lost its process, or whose final reply was
	// accepted. Nothing was recorded.
	ErrRunNotActive = history.ErrNotActive
	ErrRunFinishing = history.ErrFinishing
	// ErrSteeringInvalid refuses steering whose message or request ID is
	// invalid; it is also set with ErrRequestReused. Nothing was recorded.
	ErrSteeringInvalid = history.ErrInvalid
)

// Workspace returns the canonical workspace path: absolute and free of
// symlinks, the key its conversations and runs are bound to.
func (rt *Runtime) Workspace() (string, error) { return rt.canonicalWorkspace() }

// Recover records a recovery decision for every dead unfinished run of
// the data directory, as each durable prompt does before it is accepted,
// and emits EventRecovered for each decision and EventRecoveryFailed for
// each run that cannot be read. A run whose owner is alive, in this or
// another process, is left untouched. Nothing is resumed or retried and no
// model is contacted. observe may be nil.
func (rt *Runtime) Recover(ctx context.Context, observe func(Event)) error {
	store, _, err := rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return recoverRuns(ctx, store, serialized(observe))
}

// ErrStaleRevision refuses a pinned continuation: the latest run changed.
var ErrStaleRevision = history.ErrStaleRevision

// ConversationRevision returns the latest accepted run of an exact ID in
// this runtime's workspace. It never contacts a model.
func (rt *Runtime) ConversationRevision(ctx context.Context, id string) (string, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.ConversationRevision(ctx, workspace, id)
}

// ResolveConversation returns the full ID of an exact or uniquely abbreviated
// conversation in this workspace, without loading its transcript.
func (rt *Runtime) ResolveConversation(ctx context.Context, id string) (string, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.Resolve(ctx, workspace, id)
}

// ErrConversationNotFound identifies an unknown exact workspace conversation.
var ErrConversationNotFound = history.ErrNotFound

// Conversations lists the saved conversations of the workspace.
func (rt *Runtime) Conversations(ctx context.Context) ([]Conversation, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.List(ctx, workspace)
}

// Turns returns the turns of conversation id in the workspace.
func (rt *Runtime) Turns(ctx context.Context, id string) ([]Turn, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.Show(ctx, workspace, id)
}

// ContextView is what a continuation of a conversation would send now for
// its earlier turns, against a context limit. It is metadata only.
type ContextView struct {
	ConversationID string
	Bytes          int // total of the turns, earlier masks applied
	Limit          int
	// Masked counts the tool results already sent masked, and MaskedBytes
	// the original bytes they hide.
	Masked, MaskedBytes int
	// Relief is what the next continuation would mask under Limit before
	// its first request, without a prompt. Relief.Results is 0 when the
	// turns fit; a continuation is refused when Relief.Size still exceeds
	// Limit.
	Relief inference.Relief
	Turns  []TurnContext
}

// TurnContext is what one earlier turn adds to a continuation.
type TurnContext struct {
	Outcome  string
	Bytes    int
	Retained bool // sent as retained context, otherwise as a summary
	Unknown  int  // calls whose effect is unknown
	Masked   int  // tool results sent masked
}

// Context measures what a continuation of conversation id would send for
// its earlier turns under limit bytes (0: model default), and
// what masking would relieve. It changes nothing and contacts no model.
// Its errors are safe to show.
func (rt *Runtime) Context(ctx context.Context, id string, limit int) (ContextView, error) {
	if limit < 0 || limit > inference.MaxContextBytes {
		return ContextView{}, &inference.InputError{Field: "context", Message: "the context limit is outside the allowed range"}
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return ContextView{}, err
	}
	defer func() { _ = store.Close() }()
	conv, target, _, err := store.BoundTarget(ctx, workspace, id)
	if limit == 0 {
		limit = inference.DefaultContextBytes(target.Model)
	}
	var turns []history.Turn
	if err == nil {
		turns, err = store.Show(ctx, workspace, conv)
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
			err = errors.New(ie.Message) // a record problem, not user input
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

// unknownCalls counts the calls of t whose effect is unknown.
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

// RunRecord returns the work history of a run. It reads the store only.
func (rt *Runtime) RunRecord(ctx context.Context, runID string) (RunRecord, error) {
	store, _, err := rt.openHistory(ctx)
	if err != nil {
		return RunRecord{}, err
	}
	defer func() { _ = store.Close() }()
	return store.Inspect(ctx, runID)
}

// Changes returns the recorded changes of the workspace file at path,
// which may be relative to the workspace or absolute, and may be gone.
// A path outside the workspace is ErrOutsideWorkspace.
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

// workspacePath resolves arg against workspace (already free of symlinks)
// and returns it as a slash-separated path inside the workspace. The parent
// directory is resolved when it exists, so a symlinked spelling of the
// workspace still matches; the file itself may be gone.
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

// Steer records message as steering for a live run of the workspace. The
// run delivers it before its next model request. It contacts no model;
// resending requestID (default: random) records nothing new.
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

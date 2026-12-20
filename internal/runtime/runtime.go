// Package runtime is the headless owner of Callosum work on one computer.
//
// A Runtime validates a Request and owns everything that follows: recovery
// of dead runs, admission of the turn, the grant and its tools, project
// guidance, the work history, steering, the delegation tree, cancellation
// and the terminal record. A client (a CLI, a host, a test) supplies the
// data directory, the workspace, the model configuration and a context, and
// renders the typed events and results it gets back. Nothing here reads the
// process environment or current directory, writes to a terminal, starts
// Callosum as a process or decides an exit status.
//
// Cancelling the context of Run is the request to stop: the runtime records
// the accepted cancellation before it stops the run and its delegated
// subtree. Its deadline bounds the whole delegation tree.
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// Limits of the run a client starts. A root can never spend more requests
// than its delegation tree; delegated children keep the library defaults.
const (
	DefaultMaxRequests = 32
	MaxRequests        = delegation.MaxRequests
	DefaultMaxCalls    = 64
	MaxCalls           = 256
	// MaxRequestID is the longest request ID, in bytes.
	MaxRequestID = 256
	// GuidanceFile is the workspace file read as project guidance.
	GuidanceFile = localtools.GuidanceFile
)

// Errors of the paths a client supplies.
var (
	// ErrNoDataDir means Options.DataDir is empty.
	ErrNoDataDir = errors.New("no data directory was given")
	// ErrDataDirRelative means Options.DataDir is not absolute.
	ErrDataDirRelative = errors.New("the data directory must be absolute")
	// ErrWorkspaceUnresolved means Options.Workspace cannot be resolved.
	ErrWorkspaceUnresolved = errors.New("cannot resolve workspace")
	// ErrWorkspace means the workspace cannot be opened with the grant.
	ErrWorkspace = errors.New("cannot open current workspace with requested access")
	// ErrStoreFailed ends a run whose work history could not be saved.
	ErrStoreFailed = errors.New("work history could not be saved; the run stopped and stays unfinished until the next durable prompt recovers it as interrupted")
	// ErrOutsideWorkspace refuses a path history query outside the workspace.
	ErrOutsideWorkspace = errors.New("the path must name a file inside the current workspace")
)

// DefaultDataDir returns the data directory for an explicit override, or
// the default below userHome, or "" when neither is known. It is the one
// place that knows the default layout; the Runtime validates the result.
func DefaultDataDir(override, userHome string) string {
	switch {
	case override != "":
		return override
	case userHome != "":
		return filepath.Join(userHome, ".callosum")
	}
	return ""
}

// ToolCall performs one tool call of a workspace.
type ToolCall = func(context.Context, string, json.RawMessage) (string, error)

// Options are the explicit surroundings of a Runtime.
type Options struct {
	// DataDir is the absolute private directory of the durable history.
	// Only ephemeral runs work without it.
	DataDir string
	// Workspace is the absolute directory runs work in and conversations
	// belong to. Only runs without tools that save nothing work without it.
	Workspace string
	// Granter names who grants a run its access, or "" if unknown.
	Granter string
	// Seams are for tests of crash and fault behavior; zero in production.
	Seams Seams
}

// Seams let a test intercept a Runtime. The zero value changes nothing.
type Seams struct {
	// Barrier is called at named points of a durable run.
	Barrier func(name string)
	// WrapCall wraps the tool call of every workspace a run opens.
	WrapCall func(ToolCall) ToolCall
	// StoreWait bounds each work-history write (default 5s).
	StoreWait time.Duration
	// TreeRequests narrows the shared model request limit of a delegation
	// tree (default MaxRequests).
	TreeRequests int
}

// Runtime runs and inspects work for one data directory and workspace. It
// holds no open resources between calls and is safe for concurrent use;
// each call opens the history it needs, as separate processes would.
type Runtime struct {
	opt Options
}

// New returns a Runtime. Paths are validated when an operation needs them.
func New(o Options) *Runtime { return &Runtime{opt: o} }

func (rt *Runtime) hit(name string) {
	if rt.opt.Seams.Barrier != nil {
		rt.opt.Seams.Barrier(name)
	}
}

func (rt *Runtime) wrap(call ToolCall) ToolCall {
	if rt.opt.Seams.WrapCall != nil {
		return rt.opt.Seams.WrapCall(call)
	}
	return call
}

// bounded returns a context for one store write that the run's
// cancellation does not cancel.
func (rt *Runtime) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	wait := rt.opt.Seams.StoreWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	return context.WithTimeout(context.WithoutCancel(ctx), wait)
}

func (rt *Runtime) treeRequests() int {
	if n := rt.opt.Seams.TreeRequests; n > 0 {
		return n
	}
	return MaxRequests
}

// openHistory opens the store and returns the canonical workspace path,
// the key conversations are bound to.
func (rt *Runtime) openHistory(ctx context.Context) (*history.Store, string, error) {
	switch {
	case rt.opt.DataDir == "":
		return nil, "", ErrNoDataDir
	case !filepath.IsAbs(rt.opt.DataDir):
		return nil, "", ErrDataDirRelative
	}
	workspace, err := rt.canonicalWorkspace()
	if err != nil {
		return nil, "", err
	}
	store, err := history.Open(ctx, rt.opt.DataDir)
	return store, workspace, err
}

// canonicalWorkspace is the absolute workspace path free of symlinks.
func (rt *Runtime) canonicalWorkspace() (string, error) {
	// A relative path would depend on the process's current directory.
	if !filepath.IsAbs(rt.opt.Workspace) {
		return "", ErrWorkspaceUnresolved
	}
	abs, err := filepath.EvalSymlinks(rt.opt.Workspace)
	if err != nil {
		return "", ErrWorkspaceUnresolved
	}
	return abs, nil
}

// openWorkspace opens the workspace with the tools a grants.
func (rt *Runtime) openWorkspace(a inference.Access) (*localtools.Workspace, error) {
	open := localtools.Open
	switch a {
	case inference.AccessNative:
		open = localtools.OpenNative
	case inference.AccessWrite:
		open = localtools.OpenWritable
	case inference.AccessNone, inference.AccessReadOnly:
	}
	if !filepath.IsAbs(rt.opt.Workspace) {
		return nil, ErrWorkspace
	}
	ws, err := open(rt.opt.Workspace)
	if err != nil {
		return nil, ErrWorkspace
	}
	return ws, nil
}

// openTools opens the workspace with the tools access grants, or returns
// nil for a run without tools.
func (rt *Runtime) openTools(access inference.Access) (*localtools.Workspace, ToolCall, error) {
	if access == inference.AccessNone {
		return nil, nil, nil
	}
	ws, err := rt.openWorkspace(access)
	if err != nil {
		return nil, nil, err
	}
	return ws, rt.wrap(ws.Call), nil
}

// projectGuidance reads the project guidance of a workspace opened for a
// tool grant and emits whether it was loaded, with its size and digest, or
// why it was skipped. Its content is never emitted, logged or stored. It
// returns the content, or "" when skipped.
func projectGuidance(ws *localtools.Workspace, emit func(Event)) string {
	g := ws.Guidance()
	emit(Event{Kind: EventGuidance, Guidance: &Guidance{Path: GuidanceFile, Loaded: g.Loaded(), Bytes: g.Size, SHA256: g.SHA256, Skipped: g.Skipped}})
	if !g.Loaded() {
		return ""
	}
	return g.Text
}

// Request asks for one run. The zero value of every optional field means
// "not asked for"; the runtime never infers a grant.
type Request struct {
	// Prompt is the user's message.
	Prompt string
	// Model is the gateway and model to run with. A zero Budget field
	// uses DefaultMaxRequests or DefaultMaxCalls.
	Model inference.Config
	// Access selects the tools of this run only (default: none). An
	// earlier run's access is never restored. It is the legacy grant mode:
	// see policy.go.
	Access inference.Access
	// Ephemeral runs without saving anything. It excludes every field
	// below.
	Ephemeral bool
	// Conversation continues a saved conversation. While its latest run
	// is live, the message becomes a follow-up answered from a snapshot.
	Conversation string
	// FollowUpDuring, with Conversation, pins the message to this run: it
	// is a follow-up while the run is the conversation's live one and is
	// refused otherwise, never the conversation's next turn. A client that
	// showed the run as working sets it. A follow-up takes no tools,
	// budget or retention.
	FollowUpDuring string
	// HandoffOf starts a new conversation from a handoff record of this one.
	HandoffOf string
	// AskDuring asks a side question during this live run.
	AskDuring string
	// Retain stores replies, tool arguments and results for later turns.
	Retain bool
	// RequestID names the request so that resending it starts nothing new
	// (default: random).
	RequestID string
	// MaxContextBytes caps the context a continuation rebuilds, from 1 to
	// inference.MaxContextBytes (default: that maximum).
	MaxContextBytes int
}

// ValidRequestID reports whether id can name a request.
func ValidRequestID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= MaxRequestID && strings.IndexFunc(id, unicode.IsControl) < 0
}

// ValidBudget reports whether b is within the limits of a root run. A zero
// field selects its default.
func ValidBudget(b inference.Budget) bool {
	return b.MaxRequests >= 0 && b.MaxRequests <= MaxRequests && b.MaxCalls >= 0 && b.MaxCalls <= MaxCalls
}

// normalize validates what Validate of inference does not and fills the
// defaults. limited reports whether the client set a budget.
func (r *Request) normalize() (limited bool, err error) {
	limited = r.Model.Budget != (inference.Budget{})
	switch {
	case !ValidBudget(r.Model.Budget):
		return false, &inference.InputError{Field: "budget", Message: "the run budget is outside the allowed limits"}
	case r.RequestID != "" && !ValidRequestID(r.RequestID):
		return false, &inference.InputError{Field: "request", Message: "the request ID is invalid"}
	case r.MaxContextBytes < 0 || r.MaxContextBytes > inference.MaxContextBytes:
		return false, &inference.InputError{Field: "context", Message: "the context limit is outside the allowed range"}
	case r.Ephemeral && (r.Conversation != "" || r.HandoffOf != "" || r.AskDuring != "" || r.Retain):
		return false, &inference.InputError{Field: "ephemeral", Message: "an ephemeral run saves nothing and cannot continue, hand off, ask during or retain saved work"}
	case exclusive(r.Conversation, r.HandoffOf, r.AskDuring) > 1:
		return false, &inference.InputError{Field: "request", Message: "a run continues a conversation, hands one off or asks during a run, not several at once"}
	case r.FollowUpDuring != "" && (r.Conversation == "" || limited || r.Retain || r.Access != "" && r.Access != inference.AccessNone):
		return false, &inference.InputError{Field: "follow_up", Message: "a follow-up pinned to a run names its conversation and takes no tools, budget or retention"}
	}
	if r.Access == "" {
		r.Access = inference.AccessNone
	}
	if r.Model.Budget.MaxRequests == 0 {
		r.Model.Budget.MaxRequests = DefaultMaxRequests
	}
	if r.Model.Budget.MaxCalls == 0 {
		r.Model.Budget.MaxCalls = DefaultMaxCalls
	}
	if r.RequestID == "" {
		r.RequestID = rand.Text()
	}
	if r.MaxContextBytes == 0 {
		r.MaxContextBytes = inference.MaxContextBytes
	}
	return limited, nil
}

func exclusive(values ...string) int {
	n := 0
	for _, v := range values {
		if v != "" {
			n++
		}
	}
	return n
}

// Run performs req and returns the root run's result once the run and
// every run it delegated to have settled. observe, which may be nil,
// receives every event; calls are serialized, also across delegated runs.
//
// ctx must have a deadline: it bounds the run and its delegation tree.
// Cancelling ctx stops them after the accepted cancellation is recorded.
// When a completed root has descendants still working, Run emits
// EventDraining with the root's final result and keeps waiting for them;
// they stop at the deadline, or when ctx is cancelled.
//
// err is an *inference.InputError when the request is invalid and a
// *RefusalError when it was not admitted; in both cases nothing was sent.
// Otherwise the result holds the run's single terminal outcome, and err
// reports that its record could not be saved.
func (rt *Runtime) Run(ctx context.Context, req Request, observe func(Event)) (inference.Result, error) {
	emit := serialized(observe)
	limited, err := req.normalize()
	if err != nil {
		return inference.Result{}, err
	}
	if req.Ephemeral {
		return rt.runEphemeral(ctx, req, emit)
	}
	return rt.runDurable(ctx, req, limited, emit)
}

// runEphemeral runs req without saving anything.
func (rt *Runtime) runEphemeral(ctx context.Context, req Request, emit func(Event)) (inference.Result, error) {
	progress := func(e inference.Event) { emit(Event{Kind: EventProgress, Progress: e}) }
	if req.Access == inference.AccessNone {
		return inference.Run(ctx, req.Model, req.Prompt, progress)
	}
	workspace, err := rt.openWorkspace(req.Access)
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { _ = workspace.Close() }()
	tools := inference.Tools{Access: req.Access, Call: rt.wrap(workspace.Call), Guidance: projectGuidance(workspace, emit)}
	return inference.RunEphemeral(ctx, req.Model, req.Prompt, progress, tools)
}

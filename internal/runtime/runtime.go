// Package runtime is the headless owner of Callosum work on one computer.
//
// A Runtime validates a Request and owns everything that follows: recovery
// of dead runs, admission of the turn, the workspace and its writer slot,
// the model configuration, project guidance, skills, the work history,
// steering, the delegation tree, cancellation and the terminal record.
//
// Every run is an agent run in the workspace, trusted with list, read, find,
// grep, code, write, edit and shell without grants or approval (ADR 0011), except
// the text-only interactions: a side question during a live run, and a
// message to a conversation whose latest run is live, which becomes a
// follow-up. Those are not agents and are offered no tools. Only one agent
// run at a time works in a workspace; a second is refused with
// ErrWorkspaceBusy before anything is recorded or sent. A client (a CLI, a host, a test) supplies the
// data directory, the workspace, its environment defaults, what a request
// chooses and a context, and renders the typed events and results it gets
// back. The runtime resolves the model configuration of every run from the
// request, those defaults and the settings files (Settings), keeps a saved
// conversation on its latest model target unless the request changes it,
// and activates the skills a request names
// (Skills). Nothing here reads the process environment or current
// directory, writes to a terminal, starts Callosum as a process or decides
// an exit status.
//
// Cancelling the context of Run is the request to stop: the runtime records
// the accepted cancellation before it stops the run and its delegated
// subtree. An explicit deadline bounds the whole delegation tree.
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const (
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
	// ErrWorkspace means the workspace cannot be opened for an agent run.
	ErrWorkspace = errors.New("cannot open the current workspace")
	// ErrWorkspaceBusy refuses an agent run while another agent run or a
	// background job, in this or another process, works in the workspace.
	// Nothing was recorded or sent; side questions, steering and follow-ups
	// to that run still work. A durable run refused for a job gets a
	// *JobBusyError, which names it.
	ErrWorkspaceBusy = errors.New("another Callosum agent run is using this workspace")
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
	// ControlSocket is an optional absolute path to the host's Unix control
	// socket, for macOS shell protection when it is outside DataDir.
	ControlSocket string
	// Workspace is the absolute directory runs work in and conversations
	// belong to. Every run needs it.
	Workspace string
	// UserHome is the absolute home directory of the user, whose
	// .agents/skills holds the user's skills, or "" for none.
	UserHome string
	// Environment looks up a default the client's environment supplies:
	// SOMA_URL, SOMA_TOKEN, SOMA_UPSTREAM, SOMA_MODEL and
	// CALLOSUM_EFFORT. A blank value is unset; nil supplies
	// nothing. These are defaults below explicit choices.
	Environment func(key string) string
	// Computers dispatches the operations of runs that select a paired
	// computer. Nil means none can be selected. Runs that select none use
	// every Computer of the hub whose control socket is in
	// DataDir/computers, if there is one.
	Computers ComputerHub
	// Disposable explicitly enables the managed container lifecycle. Nil
	// leaves it disabled and never invokes an engine.
	Disposable *computer.DockerDisposable
	// SomaDelegation enables delegated Soma enrollment with protected keys a
	// trusted embedder holds. Nil disables it.
	SomaDelegation *SomaDelegation
	// Seams are for tests of crash and fault behavior; zero in production.
	Seams Seams
}

// Seams let a test intercept a Runtime. The zero value changes nothing.
type Seams struct {
	// Barrier is called at named points of a durable run.
	Barrier func(name string)
	// WrapCall wraps the tool call of every workspace an agent run opens;
	// its delegated runs share the wrapped call.
	WrapCall func(ToolCall) ToolCall
	// StoreWait bounds each work-history write (default 5s).
	StoreWait time.Duration
	// TreeRequests sets a shared model request limit for tests. Zero is unlimited.
	TreeRequests int
	// SteerCheck is how long an idle run waits before it reads steering
	// another process may have recorded (default 250ms).
	SteerCheck time.Duration
	// Now replaces the wall clock of scheduled dispatch. Sleep replaces
	// waits for dispatch and assistant result polling; it returns after d
	// or when ctx is done.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration)
	// SquashProof replaces the GitHub lookup of workspace cleanup.
	SquashProof workspace.SquashLookup
}

// Runtime runs and inspects work for one data directory and workspace. It
// holds no open resources between calls and is safe for concurrent use;
// each call opens the history it needs, as separate processes would.
type Runtime struct {
	opt Options
	// running maps the ID of each run of a delegation tree this Runtime
	// owns to its node, so that Steer wakes it at once when idle. Steering
	// from another process is found by the idle run's store check.
	running sync.Map
}

// New returns a Runtime. Paths are validated when an operation needs them.
func New(o Options) *Runtime {
	return &Runtime{opt: o}
}

// WithControlSocket returns a fresh Runtime with the same configuration and
// the given Unix control socket. Use it before starting a host, not to change
// the control socket of a running host.
func (rt *Runtime) WithControlSocket(path string) *Runtime {
	opt := rt.opt
	opt.ControlSocket = path
	return New(opt)
}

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

// openHistory opens the store and returns the canonical workspace path,
// the key conversations are bound to.
func (rt *Runtime) openHistory(ctx context.Context) (*history.Store, string, error) {
	switch {
	case rt.opt.DataDir == "":
		return nil, "", ErrNoDataDir
	case !filepath.IsAbs(rt.opt.DataDir):
		return nil, "", ErrDataDirRelative
	}
	dir, unresolved := rt.canonicalWorkspace()
	if unresolved != nil && !filepath.IsAbs(rt.opt.Workspace) {
		return nil, "", unresolved
	}
	store, err := rt.openStore(ctx)
	if err != nil || unresolved == nil {
		return store, dir, err
	}
	if dir, err = rt.recordedWorkspace(ctx, store); err != nil {
		_ = store.Close() // the missing workspace is the error to report
		return nil, "", err
	}
	return store, dir, nil
}

// resolveExisting resolves the symlinks of the existing parents of path.
func resolveExisting(path string) string {
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(resolved, strings.TrimPrefix(path, parent))
		}
		if parent == filepath.Dir(parent) {
			return path
		}
	}
}

// recordedWorkspace is the canonical workspace, or the path of a retired one,
// whose history stays readable although its directory was moved.
func (rt *Runtime) recordedWorkspace(ctx context.Context, store *history.Store) (string, error) {
	dir, unresolved := rt.canonicalWorkspace()
	if unresolved == nil || !filepath.IsAbs(rt.opt.Workspace) {
		return dir, unresolved
	}
	dir = resolveExisting(filepath.Clean(rt.opt.Workspace))
	_, retired, err := store.RetiredWorkspace(ctx, dir)
	if err != nil {
		return "", err
	}
	if !retired {
		return "", unresolved
	}
	return dir, nil
}

// openStore opens the configured history without requiring a workspace.
func (rt *Runtime) openStore(ctx context.Context) (*history.Store, error) {
	switch {
	case rt.opt.DataDir == "":
		return nil, ErrNoDataDir
	case !filepath.IsAbs(rt.opt.DataDir):
		return nil, ErrDataDirRelative
	}
	return history.Open(ctx, rt.opt.DataDir)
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

// openWorkspace opens the workspace for an agent run, with every tool. It
// takes the workspace's writer slot until Close: while another agent run
// holds it, it fails with ErrWorkspaceBusy.
func (rt *Runtime) openWorkspace() (*localtools.Workspace, error) {
	if !filepath.IsAbs(rt.opt.Workspace) {
		return nil, ErrWorkspace
	}
	ws, err := localtools.OpenRuntime(rt.opt.Workspace, localtools.ShellProtection{
		DataDir: rt.opt.DataDir, ControlSocket: rt.opt.ControlSocket,
	})
	switch {
	case errors.Is(err, localtools.ErrBusy):
		return nil, ErrWorkspaceBusy
	case err != nil:
		return nil, ErrWorkspace
	}
	return ws, nil
}

// projectGuidance reads the project guidance of a workspace opened for an
// agent run and emits whether it was loaded, with its size and digest, or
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
// "not asked for".
type Request struct {
	// Prompt is the user's message.
	Prompt string
	// Name is the optional title of a new saved conversation.
	Name string
	// ScheduleTitle gives the host ownership of work that can outlive the first reply.
	ScheduleTitle func(func(context.Context))
	// Placement optionally creates an isolated checkout for a new conversation.
	Placement SessionPlacement
	// Machine selects local, a saved role, or an exact Computer/workspace.
	// A continuation inherits the resolved machine unless this is set.
	Machine       string
	launchChoice  string
	placedSession bool
	// Model is what the request itself chooses of the gateway, model and
	// reasoning effort. A continuation keeps its endpoint and takes blank
	// upstream, model and effort fields from its latest saved run. Other
	// blanks use the defaults (see Settings). Effort may be EffortDefault
	// to send none. A zero Budget field imposes no count limit.
	Model inference.Config
	// MCPServerFile optionally names an absolute user-owned stdio server
	// definition outside the workspace. It applies to this agent run only,
	// not children or text-only interactions, and is never persisted. Only
	// variables explicitly named by the definition are read from the host.
	MCPServerFile string
	// Computer and ComputerWorkspace select one paired computer and one of
	// its advertised workspaces for this agent run only: the run is offered
	// Computer tools on exactly that pair, never another,
	// and nothing is persisted. Both or neither are set. Without them the
	// run can discover and use every Computer paired with this runtime.
	Computer, ComputerWorkspace string
	sessionRemoteOnly           bool
	sessionLocalOnly            bool
	// Skills names the skills to activate for this agent run only, in
	// order, at most MaxSkills. They are sent labeled untrusted in the
	// system prompt, count toward the context limit and are never saved:
	// a later turn sends none unless it names them again.
	Skills []string
	// Attachments are absolute paths of files to send with the prompt. They
	// are copied into the data directory before the run is accepted, so a
	// saved conversation keeps them. Images are sent to the model, also on
	// later turns; other files are named for its tools.
	Attachments []string
	// Questions lets the run ask the user a question and wait for the answer
	// (see ReadUserQuestions and AnswerUserQuestion). It applies to this agent
	// run only, not to runs it delegates.
	Questions bool
	// Ephemeral runs without saving anything. It excludes every field
	// below.
	Ephemeral bool
	// Conversation continues a saved conversation as a new agent run.
	// While its latest run is live, the message becomes a text-only
	// follow-up answered from a snapshot instead.
	Conversation string
	// FollowUpDuring, with Conversation, pins the message to this run: it
	// is a follow-up while the run is the conversation's live one and is
	// refused otherwise, never the conversation's next turn. A client that
	// showed the run as working sets it. A follow-up takes no tools,
	// budget or retention.
	FollowUpDuring string
	// NextTurn, with Conversation, admits the message only as the
	// conversation's next agent run: while its latest run is live it is
	// refused (RefusedConversationLive) instead of becoming a follow-up. A
	// client that offers steering for live work, such as a host, sets it.
	NextTurn bool
	// ExpectedRunID pins a NextTurn to the conversation's latest accepted run.
	ExpectedRunID string
	// HandoffOf starts a new conversation from a handoff record of this one.
	HandoffOf string
	// AskDuring asks a text-only side question during this live run.
	AskDuring string
	// Retain stores replies, tool arguments and results for later turns.
	Retain bool
	// RequestID names the request so that resending it starts nothing new
	// (default: random).
	RequestID string
	// MaxContextBytes caps the context a continuation rebuilds, from 1 to
	// inference.MaxContextBytes (default: model dependent).
	MaxContextBytes int

	// assistantProfileID selects turn-local profile context by stable ID.
	// Only set it on an interactive durable turn routed to that assistant;
	// it does not select the agent or authorize access to a conversation.
	assistantProfileID      string
	assistantRoute          *history.AssistantRoute
	projectTurnWorkID       string
	projectAssignmentWorkID string
	assignmentGuidance      string
	assistantChatID         string
	projectChatWorkID       string
	projectSessionReplyTo   string
	reportSource            string
	continuationReport      string
	continuationPlan        *history.ContinuationPlan
	projectChatStartSession func(inference.SessionStart) error
	assistantChatStartWork  func(inference.SessionStart) error
	assistantChatControl    func(context.Context, inference.SessionControl) (string, error)
	queuedMessageID         string
	questionRoute           questionRoute
	chatMCPAssistantID      string // set only by a user-started dedicated assistant chat
}

// ValidRequestID reports whether id can name a request.
func ValidRequestID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= MaxRequestID && strings.IndexFunc(id, unicode.IsControl) < 0
}

// ValidBudget reports whether b is within the limits of a root run. A zero
// field imposes no count limit.
func ValidBudget(b inference.Budget) bool {
	return b.MaxRequests >= 0 && b.MaxCalls >= 0
}

// normalize validates what Validate of inference does not and fills the
// defaults. limited reports whether the client set a budget.
func (r *Request) normalize() (limited bool, err error) {
	if err := r.validateSessionSettings(); err != nil {
		return false, err
	}
	limited = r.Model.Budget != (inference.Budget{})
	switch {
	case r.MCPServerFile != "" && (r.AskDuring != "" || r.FollowUpDuring != ""):
		return false, &inference.InputError{Field: "mcp", Message: "MCP requires an ordinary agent run; nothing was started or sent"}
	case (r.Computer == "") != (r.ComputerWorkspace == ""):
		return false, &inference.InputError{Field: "computer", Message: "a computer and its workspace are chosen together; nothing was started or sent"}
	case r.Computer != "" && (r.AskDuring != "" || r.FollowUpDuring != ""):
		return false, &inference.InputError{Field: "computer", Message: "a computer requires an ordinary agent run; nothing was started or sent"}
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
	case r.FollowUpDuring != "" && (r.Conversation == "" || limited || r.Retain || r.MaxContextBytes != 0):
		return false, &inference.InputError{Field: "follow_up", Message: "a follow-up pinned to a run names its conversation and takes no limits or retention"}
	case r.ExpectedRunID != "" && !r.NextTurn:
		return false, &inference.InputError{Field: "expected_run_id", Message: "a revision pin requires a next turn"}
	case r.NextTurn && (r.Conversation == "" || r.FollowUpDuring != ""):
		return false, &inference.InputError{Field: "next_turn", Message: "a next turn names its conversation and is not a follow-up"}
	case len(r.Skills) > 0 && (r.AskDuring != "" || r.FollowUpDuring != ""):
		return false, &inference.InputError{Field: "skills", Message: "a side question or follow-up is text-only and takes no skills"}
	}
	if len(r.Attachments) > 0 && (r.Ephemeral || r.AskDuring != "" || r.FollowUpDuring != "") {
		return false, &inference.InputError{Field: "attachments", Message: "attachments need an ordinary saved turn; nothing was started or sent"}
	}
	if err := checkSkillNames(r.Skills); err != nil {
		return false, err
	}
	if r.RequestID == "" {
		r.RequestID = rand.Text()
	}
	return limited, nil
}

func (r Request) validateSessionSettings() error {
	switch {
	case r.Name != "" && !validName(r.Name):
		return &inference.InputError{Field: "name", Message: "use a printable conversation name without surrounding space"}
	case (r.Name != "" || r.Placement != (SessionPlacement{})) && (r.Ephemeral || r.Conversation != "" || r.HandoffOf != "" || r.AskDuring != ""):
		return &inference.InputError{Field: "placement", Message: "name and checkout placement require a new saved conversation"}
	case !r.Placement.Worktree && (r.Placement.Revision != "" || r.Placement.Branch != ""):
		return &inference.InputError{Field: "placement", Message: "branch and revision require a new worktree"}
	case r.Machine != "" && (r.Ephemeral || r.AskDuring != "" || r.FollowUpDuring != "" || r.HandoffOf != "" || r.Computer != ""):
		return machineInput("machine requires an ordinary saved turn and cannot be combined with a per-turn Computer")
	case r.Questions && (r.Ephemeral || r.AskDuring != "" || r.FollowUpDuring != ""):
		return &inference.InputError{Field: "questions", Message: "questions need an ordinary saved turn; nothing was started or sent"}
	}
	return nil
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

// RunContext gives the owner a cancellable execution. A zero timeout adds
// no deadline; an existing parent deadline still applies.
func RunContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout == 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, timeout)
}

// Run performs req and returns the root run's result once the run and
// every run it delegated to have settled. observe, which may be nil,
// receives every event; calls are serialized, also across delegated runs.
//
// An optional context deadline bounds the run and its delegation tree.
// Cancelling ctx stops them after the accepted cancellation is recorded.
// When a completed root has descendants still working, Run emits
// EventDraining with the root's final result and keeps waiting for them;
// they stop at the deadline, or when ctx is cancelled.
//
// err is an *inference.InputError when the request is invalid, a
// *RefusalError when it was not admitted, and ErrWorkspaceBusy or
// ErrWorkspace when its agent run cannot work in the workspace; in each
// case nothing was recorded or sent.
// Otherwise the result holds the run's single terminal outcome, and err
// reports that its record could not be saved.
func (rt *Runtime) Run(ctx context.Context, req Request, observe func(Event)) (inference.Result, error) {
	return rt.run(ctx, req, "", observe)
}

func (rt *Runtime) run(ctx context.Context, req Request, assistantTriggerID string, observe func(Event)) (inference.Result, error) {
	emit := serialized(observe)
	limited, err := req.normalize()
	if err != nil {
		return inference.Result{}, err
	}
	req.questionRoute.enabled = req.questionRoute.enabled || req.Questions
	if req.Ephemeral {
		return rt.runEphemeral(ctx, req, emit)
	}
	if req.Placement.Worktree {
		return rt.runPlaced(ctx, req, limited, assistantTriggerID, emit)
	}
	return rt.runDurable(ctx, req, limited, assistantTriggerID, emit)
}

// runEphemeral runs req as an agent run without saving anything.
func (rt *Runtime) runEphemeral(ctx context.Context, req Request, emit func(Event)) (inference.Result, error) {
	eff, err := rt.loadSettings(req.Model)
	if err != nil {
		return inference.Result{}, err
	}
	eff = rt.withAccount(ctx, eff, req)
	cfg, err := rt.target(ctx, eff, req)
	if err != nil {
		return inference.Result{}, err
	}
	progress := func(e inference.Event) { emit(Event{Kind: EventProgress, Progress: e}) }
	workspace, err := rt.openWorkspace()
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { _ = workspace.Close() }()
	emitSettings(eff, emit)
	active, err := rt.activate(req.Skills, false, emit)
	if err != nil {
		return inference.Result{}, err
	}
	tools := inference.Tools{Call: rt.wrap(workspace.Call), Guidance: projectGuidance(workspace, emit), Skills: active}
	client, err := rt.attachMCP(req.MCPServerFile, emit)
	if err != nil {
		return inference.Result{}, err
	}
	if client != nil {
		defer client.Close()
		tools.MCP = client
	}
	remote, err := rt.attachComputers(req, true)
	if err != nil {
		return inference.Result{}, err
	}
	if remote != nil {
		defer remote.Close()
		tools.Remote = remote
	}
	cfg.ParallelWorkspaceReads = rt.opt.Seams.WrapCall == nil
	return inference.RunEphemeral(ctx, cfg, req.Prompt, progress, tools)
}

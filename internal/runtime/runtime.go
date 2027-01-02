package runtime

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const (
	MaxRequestID = 256
	GuidanceFile = localtools.GuidanceFile
)

var (
	ErrNoDataDir           = errors.New("no data directory was given")
	ErrDataDirRelative     = errors.New("the data directory must be absolute")
	ErrWorkspaceUnresolved = errors.New("cannot resolve workspace")
	ErrWorkspace           = errors.New("cannot open the current workspace")
	ErrWorkspaceBusy       = errors.New("the workspace is being cleaned up or is receiving files; try again shortly")
	ErrStoreFailed         = errors.New("work history could not be saved; the run stopped and stays unfinished until the next durable prompt recovers it as interrupted")
	ErrOutsideWorkspace    = errors.New("the path must name a file inside the current workspace")
)

func DefaultDataDir(override, userHome string) string {
	switch {
	case override != "":
		return override
	case userHome != "":
		return filepath.Join(userHome, ".callosum")
	}
	return ""
}

type ToolCall = func(context.Context, string, json.RawMessage) (string, error)

type Options struct {
	DataDir        string
	ControlSocket  string
	Workspace      string
	UserHome       string
	Environment    func(key string) string
	Computers      ComputerHub
	Disposable     *computer.DockerDisposable
	SomaDelegation *SomaDelegation
	Seams          Seams
}

type Seams struct {
	Barrier      func(name string)
	WrapCall     func(ToolCall) ToolCall
	StoreWait    time.Duration
	TreeRequests int
	SteerCheck   time.Duration
	// Now replaces the wall clock of scheduled dispatch. Sleep replaces
	// waits for dispatch and assistant result polling; it returns after d
	// or when ctx is done.
	Now         func() time.Time
	Sleep       func(ctx context.Context, d time.Duration)
	SquashProof workspace.SquashLookup
}

type Runtime struct {
	opt       Options
	running   *sync.Map
	jobs      *atomic.Pointer[jobs.Manager]
	queueWake chan struct{}
}

func New(o Options) *Runtime {
	return &Runtime{
		opt:       o,
		running:   &sync.Map{},
		jobs:      &atomic.Pointer[jobs.Manager]{},
		queueWake: make(chan struct{}, 1),
	}
}

func (rt *Runtime) wakeQueue() {
	if rt.queueWake == nil {
		return
	}
	select {
	case rt.queueWake <- struct{}{}:
	default:
	}
}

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

func (rt *Runtime) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	wait := rt.opt.Seams.StoreWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	return context.WithTimeout(context.WithoutCancel(ctx), wait)
}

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
		_ = store.Close()
		return nil, "", err
	}
	return store, dir, nil
}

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

func (rt *Runtime) openStore(ctx context.Context) (*history.Store, error) {
	switch {
	case rt.opt.DataDir == "":
		return nil, ErrNoDataDir
	case !filepath.IsAbs(rt.opt.DataDir):
		return nil, ErrDataDirRelative
	}
	return history.Open(ctx, rt.opt.DataDir)
}

func (rt *Runtime) canonicalWorkspace() (string, error) {
	if !filepath.IsAbs(rt.opt.Workspace) {
		return "", ErrWorkspaceUnresolved
	}
	abs, err := filepath.EvalSymlinks(rt.opt.Workspace)
	if err != nil {
		return "", ErrWorkspaceUnresolved
	}
	return abs, nil
}

func (rt *Runtime) openWorkspace(passEnv []string, secrets ...string) (*localtools.Workspace, error) {
	if !filepath.IsAbs(rt.opt.Workspace) {
		return nil, ErrWorkspace
	}
	ws, err := localtools.OpenRuntime(rt.opt.Workspace, localtools.ShellProtection{
		DataDir:       rt.opt.DataDir,
		ControlSocket: rt.opt.ControlSocket,
		PassEnv:       passEnv,
		RedactSecrets: secrets,
	})
	switch {
	case errors.Is(err, localtools.ErrBusy):
		return nil, ErrWorkspaceBusy
	case err != nil:
		return nil, ErrWorkspace
	}
	return ws, nil
}

func projectGuidance(ws *localtools.Workspace, emit func(Event)) string {
	g := ws.Guidance()
	emit(Event{Kind: EventGuidance, Guidance: &Guidance{Path: GuidanceFile, Loaded: g.Loaded(), Bytes: g.Size, SHA256: g.SHA256, Skipped: g.Skipped}})
	if !g.Loaded() {
		return ""
	}
	return g.Text
}

type Request struct {
	Prompt                      string
	Name                        string
	ScheduleTitle               func(func(context.Context))
	Placement                   SessionPlacement
	Machine                     string
	launchChoice                string
	placedSession               bool
	Model                       inference.Config
	MCPServerFile               string
	MCPServers                  []string
	AxonMCP                     string
	ReadOnly                    bool
	Background                  bool
	Computer, ComputerWorkspace string
	sessionRemoteOnly           bool
	sessionLocalOnly            bool
	Skills                      []string
	Attachments                 []string
	Questions                   bool
	Ephemeral                   bool
	Conversation                string
	FollowUpDuring              string
	Aside                       bool
	NextTurn                    bool
	ExpectedRunID               string
	HandoffOf                   string
	HandoffSummary              string
	AskDuring                   string
	Retain                      bool
	RequestID                   string
	MaxContextBytes             int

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

func ValidRequestID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= MaxRequestID && strings.IndexFunc(id, unicode.IsControl) < 0
}

func ValidBudget(b inference.Budget) bool {
	return b.MaxRequests >= 0 && b.MaxCalls >= 0
}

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
	case r.HandoffSummary != "" && (r.HandoffOf == "" || !validText(r.HandoffSummary, inference.MaxContextBytes)):
		return false, &inference.InputError{Field: "handoff_summary", Message: "a handoff summary is text and names the conversation it continues"}
	case r.FollowUpDuring != "" && (r.Conversation == "" || limited || r.Retain || r.MaxContextBytes != 0):
		return false, &inference.InputError{Field: "follow_up", Message: "a follow-up pinned to a run names its conversation and takes no limits or retention"}
	case r.ExpectedRunID != "" && !r.NextTurn:
		return false, &inference.InputError{Field: "expected_run_id", Message: "a revision pin requires a next turn"}
	case r.NextTurn && (r.Conversation == "" || r.FollowUpDuring != ""):
		return false, &inference.InputError{Field: "next_turn", Message: "a next turn names its conversation and is not a follow-up"}
	case len(r.Skills) > 0 && (r.AskDuring != "" || r.FollowUpDuring != ""):
		return false, &inference.InputError{Field: "skills", Message: "a side question or follow-up is text-only and takes no skills"}
	}
	if err := cmp.Or(r.validateAside(limited), r.validateReadOnly()); err != nil {
		return false, err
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

func (r Request) validateAside(limited bool) error {
	if r.Aside && (r.Conversation == "" || r.NextTurn || r.FollowUpDuring != "" || r.MaxContextBytes != 0 || r.AxonMCP != "" || admission{Request: r, limited: limited}.agentOptions()) {
		return &inference.InputError{Field: "aside", Message: "an aside names its conversation, is text-only and takes no limits, retention, machine, MCP server, skills, attachments or questions; nothing was started or sent"}
	}
	return nil
}

func (r Request) validateReadOnly() error {
	side := r.Ephemeral || r.AskDuring != "" || r.FollowUpDuring != ""
	switch {
	case r.ReadOnly && (side || r.Machine != "" || r.Computer != "" || r.MCPServerFile != "" || len(r.MCPServers) > 0):
		return &inference.InputError{Field: "read_only", Message: "a read-only turn is an ordinary saved local turn without MCP servers; nothing was started or sent"}
	case r.Background && (side || r.ReadOnly || r.Machine != "" || r.Computer != ""):
		return &inference.InputError{Field: "background", Message: "background commands need an ordinary saved local turn that can change files; nothing was started or sent"}
	case r.AxonMCP != "" && (side || r.ReadOnly || r.Machine != "" || r.Computer != "" || r.MCPServerFile != "" || len(r.MCPServers) > 0 || !filepath.IsAbs(r.AxonMCP)):
		return &inference.InputError{Field: "mcp", Message: "Axon's MCP servers need its absolute home directory and an ordinary saved local turn that can change files, without other MCP servers; nothing was started or sent"}
	case len(r.MCPServers) > 0 && (side || r.MCPServerFile != ""):
		return &inference.InputError{Field: "mcp", Message: "registered MCP servers need an ordinary saved turn and exclude a definition file; nothing was started or sent"}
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

func RunContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout == 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, timeout)
}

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
	workspace, err := rt.openWorkspace(eff.ShellPassEnv, cfg.Token)
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { _ = workspace.Close() }()
	emitSettings(eff, emit)
	active, err := rt.activate(req.Skills, false, emit)
	if err != nil {
		return inference.Result{}, err
	}
	tools := inference.Tools{Call: rt.wrap(workspace.Call), Environment: rt.environment(ctx), Guidance: projectGuidance(workspace, emit), Skills: active}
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

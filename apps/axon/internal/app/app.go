// Package app opens and manages Axon sessions.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/background"
	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/codemode"
	"github.com/cheetahbyte/axon/internal/compact"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/fsearch"
	"github.com/cheetahbyte/axon/internal/hooks"
	"github.com/cheetahbyte/axon/internal/mcp"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/subagent"
	"github.com/cheetahbyte/axon/internal/tools"
	cwdtool "github.com/cheetahbyte/axon/internal/tools/cwd"
	"github.com/cheetahbyte/soma/pkg/provider"
)

// defaultThinking applies when neither flags, the session, state, nor
// settings name a level.
const defaultThinking = "high"

// Session ties together an agent, its configuration, and its conversation log.
type Session struct {
	Config    *config.Config
	Agent     *agent.Agent
	Log       *session.Log
	Model     string // "provider/model"
	Thinking  string
	Info      config.ModelInfo
	Skills    []prompt.Skill
	Templates []prompt.Template
	Warnings  []string      // problems that did not stop the session, for the user
	Hooks     *hooks.Runner // nil when hooks.json could not be loaded
	Jobs      *background.Manager
	Subagents *subagent.Manager
	Scheduler *Scheduler // decides what the idle session does next; set with Agent
	Context   *compact.Manager
	Gate      *check.Gate // the main session's completion gate; subagents have none

	mcp              *mcp.Tool        // nil when mcp.json names no server
	search           *fsearch.Client  // nil when grep and find are the built-in tools
	scripts          *codemode.Engine // nil when codemode is not offered
	providerOverride core.Provider
	provider         core.Provider
	providerName     string
	modelConfig      atomic.Pointer[config.Config] // rediscovered snapshot; nil uses Config
	window           atomic.Int64                  // Info.ContextWindow, for the context manager's goroutine
	closeOnce        sync.Once
	prepare          func()
	prepareOnce      sync.Once
	workdirMu        sync.Mutex
	dir              string
	pendingPaths     map[string]bool
	onDirChange      func()
	editedMu         sync.Mutex
	subEdited        []string // by subagents' edit and write calls, for Handoff

	snapshotContextWindow bool
	isolated              bool
	host                  bool
}

// Options configures how Open creates or resumes a session.
type Options struct {
	Cwd         string
	Model       string // overrides the default when set
	Thinking    string
	Resume      string // session id or path, or "last"
	Sink        core.Sink
	System      func() string // nil selects prompt.Build over the configured sources
	User        core.User     // nil in axon ask
	OnJobExit   func()        // called after a job's exit notice has been queued with Agent.Inject
	OnJobChange func()        // a job moved to the background, or a background job ended
	// OnSubagent is the subagent manager's Wake: a child started, ended, asked, or was declined.
	OnSubagent func()
	// SubagentEvent replaces child event summaries with raw child events. It may
	// be called concurrently; snapshot payloads before returning if needed later.
	SubagentEvent func(subagentID string, e core.Event)
	OnMCP         func() // an MCP server connected, failed to connect, or was disconnected
	// OnDirChange is called after Change moved the working directory, outside
	// its lock, possibly on a tool's goroutine.
	OnDirChange func()
	// Defer leaves Skills, Subagents, Context, Agent, and the warnings about
	// them to Prepare, so that the caller can draw its prompt first. Until
	// then those fields are unset.
	Defer bool
	// ReadOnly sets the mode; nil keeps the resumed session's mode, which is
	// off for a new session.
	ReadOnly *bool
	// SnapshotContextWindow pins the compaction window to each root model request.
	SnapshotContextWindow bool
	// Config is the loaded configuration, when the caller has it; Open
	// loads it otherwise. The session owns it from then on.
	Config *config.Config
	// Isolated pins an explicit RPC catalog and confines resume to its storage root.
	Isolated bool
	// Provider serves the supplied catalog instead of constructing a Soma provider.
	Provider core.Provider
	// Host opens a conversation for a hosting client, such as a chat server.
	// System is the whole prompt. Nothing developer-specific is discovered or
	// run: no instruction files, skills, templates, hooks, checks, scope
	// fences, file search, MCP, subagent definitions, or workspace tools of
	// its own: workspace tools come only through HostTools, as guest tools.
	// It requires Isolated and System.
	Host bool
	// HostTools, in host mode, is read before every model request: builtins
	// names tools of HostBuiltins, and client adds the client's own tools,
	// including guest workspace tools when the client configured a guest.
	// nil offers context_recall only.
	HostTools func() (builtins []string, client []core.Tool)
	// HostMCP, in host mode, is the session's MCP servers from
	// mcp.NewSession, reached from codemode scripts. The session closes it.
	// nil: none.
	HostMCP *mcp.Tool
}

// HostBuiltins are the built-in tools a host session runs itself: none of
// them touches the workspace. Workspace tools reach a host session only as
// guest tools, which the RPC driver adds as client tools when the client
// configured a guest.
var HostBuiltins = []string{"codemode", "context_recall"}

// Open creates or resumes a session using the given options.
func Open(o Options) (*Session, error) { //nolint:gocognit // legacy state machine kept intact
	if o.Host && (!o.Isolated || o.System == nil) {
		return nil, errors.New("host mode requires explicit configuration and a system prompt")
	}
	cfg := o.Config
	if cfg == nil {
		if o.Isolated {
			return nil, errors.New("explicit configuration required")
		}
		var err error
		if cfg, err = config.Load(); err != nil {
			return nil, err
		}
	}
	log, resumed, err := openLog(cfg.Root, o.Cwd, o.Resume, o.Isolated)
	if err != nil {
		return nil, err
	}
	cwd := log.Cwd()
	readOnly, _ := log.Mode()
	if o.ReadOnly != nil {
		readOnly = *o.ReadOnly
	}

	ref, thinking := o.Model, o.Thinking
	logProvider, logModel, logThinking, hasModel := log.Model()
	if ref == "" && resumed && hasModel {
		ref = logProvider + "/" + logModel
		if thinking == "" {
			thinking = logThinking
		}
	}
	if ref == "" {
		ref = cfg.Settings.DefaultModel
	}
	if ref == "" || len(cfg.Providers) == 0 {
		return nil, errors.New("no Soma model selected: run axon login <soma-url> to choose a model")
	}
	pc, info, err := cfg.Model(ref)
	if err != nil {
		return nil, err
	}
	if thinking == "" {
		thinking = savedThinking(cfg, ref)
		if o.Isolated {
			thinking = info.Level(thinking)
		}
	} else if o.Isolated && !slices.Contains(info.Levels(), thinking) {
		return nil, errors.New("thinking level unsupported by selected model")
	}
	p := o.Provider
	if p == nil {
		p, err = newProvider(cfg, pc)
		if err != nil {
			return nil, err
		}
	}
	var warnings []string

	src := prompt.Sources{
		Root:            cfg.Root,
		Cwd:             cwd,
		ExtraSkillDirs:  expandHome(cfg.Settings.Paths.Skills),
		ExtraPromptDirs: expandHome(cfg.Settings.Paths.Prompts),
	}
	var runner *hooks.Runner
	if !o.Host {
		runner, err = hooks.Load(hooks.Options{
			Root:           cfg.Root,
			Cwd:            cwd,
			SessionID:      log.ID(),
			TranscriptPath: log.Path(),
			Notify: func(text string) {
				if o.Sink != nil {
					o.Sink.Emit(core.Event{Kind: core.EvNotice, Text: text})
				}
			},
		})
	}
	var hooksWarnings []string
	if err != nil {
		runner = nil
		hooksWarnings = []string{err.Error()}
	}
	var agentHooks agent.Hooks
	if runner != nil {
		agentHooks = runner
	}
	var a *agent.Agent
	s := &Session{
		Config:           cfg,
		Log:              log,
		Model:            pc.Name + "/" + info.ID,
		Thinking:         thinking,
		Info:             info,
		Hooks:            runner,
		providerOverride: o.Provider,
		provider:         p,
		providerName:     pc.Name,
		onDirChange:      o.OnDirChange,

		isolated:              o.Isolated,
		host:                  o.Host,
		snapshotContextWindow: o.SnapshotContextWindow,
	}
	s.dir = cwd
	fallback := false
	if cfg.Settings.ChangeDirectory && !o.Host {
		s.dir = log.WorkingDir()
		if _, err := os.Stat(s.dir); errors.Is(err, os.ErrNotExist) {
			warnings = append(warnings, "Working directory no longer exists: "+s.dir+". Returning to "+cwd+".")
			s.dir, fallback = cwd, true
		}
	}
	s.Warnings = append([]string(nil), warnings...)
	s.window.Store(int64(info.ContextWindow))
	s.Jobs = background.New(background.Options{
		Cwd:   cwd,
		Bash:  cfg.Settings.Bash,
		Blobs: log.Blobs(),
		OnExit: func(text string) {
			a.Inject("background", text)
			if o.OnJobExit != nil {
				o.OnJobExit()
			}
		},
		OnChange: o.OnJobChange,
	})
	s.prepare = func() {
		var (
			system      func() string
			systemParts []prompt.Part
			ts          agent.Toolset
			skills      []prompt.Skill
			templates   []prompt.Template
			defs        []subagent.Definition
			defWarnings []string
			sc          *fsearch.Client
			scWarnings  []string
			mcpTool     *mcp.Tool
			mcpWarnings []string
		)
		subagents := cfg.Settings.Subagents == nil || *cfg.Settings.Subagents
		var wg sync.WaitGroup
		wg.Add(4)
		go func() { defer wg.Done(); skills = prompt.LoadSkills(src) }()
		go func() { defer wg.Done(); templates = prompt.LoadTemplates(src) }()
		go func() {
			defer wg.Done()
			sc, scWarnings = fsearch.Start(context.Background(), cfg.Root, cfg.Settings.Search, cwd)
		}()
		go func() { defer wg.Done(); mcpTool, mcpWarnings = mcp.New(cfg.Root, o.OnMCP) }()
		if subagents {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defs, defWarnings = agentdef.LoadDefinitions(append([]string{filepath.Join(cfg.Root, "agents")}, expandHome(cfg.Settings.Paths.Agents)...))
			}()
		}
		wg.Wait()
		if o.Defer {
			if _, resolved, err := cfg.Model(ref); err == nil {
				info = resolved
				s.Info = resolved
				s.window.Store(int64(resolved.ContextWindow))
			}
		}
		s.Templates = templates
		warnings = append(append(warnings, defWarnings...), hooksWarnings...)
		s.Skills = skills
		all := tools.All()
		if o.User == nil {
			all = slices.DeleteFunc(slices.Clone(all), func(t core.Tool) bool {
				return t.Spec().Name == "ask_user_question"
			})
		}
		if sc != nil || len(scWarnings) > 0 {
			warnings = append(warnings, scWarnings...)
			if sc != nil {
				s.search = sc
				all = withSearch(all, sc.Tools())
				src.ToolGuidance = sc.Guidance()
			}
		}
		warnings = append(warnings, mcpWarnings...)
		var (
			remote  codemode.Remote
			resolve func(string) (core.Tool, bool)
			scripts bool
		)
		if mcpTool != nil {
			s.mcp = mcpTool
			mcpTool.SetCwd(cwd)
			if on := cfg.Settings.Codemode; on != nil && !*on {
				if names := mcpTool.ServersWith(mcp.Codemode); len(names) > 0 {
					warnings = append(warnings, fmt.Sprintf("codemode is off, so the tools of the MCP servers %s are not reachable", strings.Join(names, ", ")))
				}
			}
			remote, resolve = mcpTool, mcpTool.Resolve
			scripts = mcpTool.Offers()
		}
		if on := cfg.Settings.Codemode; on != nil {
			scripts = *on
		}
		var declare func([]core.ToolSpec) core.Tool
		childTools := all
		if scripts {
			s.scripts = codemode.New()
			t := codemode.NewTool(s.scripts, log, remote)
			declare = func(specs []core.ToolSpec) core.Tool {
				codemode.Declare(t, specs)
				return t
			}
			childTools = append(slices.Clone(all), t)
		}
		if guide := mcpGuidance(mcpTool, scripts); guide != "" {
			src.ToolGuidance = strings.TrimSpace(src.ToolGuidance + "\n\n" + guide)
		}
		s.Gate = check.NewGate(check.Options{
			Root: cfg.Root, Settings: cfg.Settings.Check, Log: log, Sink: o.Sink,
			Running: func() int { return s.Subagents.Running() }, Dir: s.Dir,
		})
		s.Subagents = subagent.New(subagent.Options{
			Observe:      s.Gate,
			Config:       cfg,
			ModelConfig:  s.ModelConfig,
			Cwd:          cwd,
			ParentLog:    log,
			Sources:      src,
			Skills:       skills,
			Tools:        childTools,
			Definitions:  defs,
			ParentSystem: func() string { return system() },
			// Read from the agent, under its lock, because /model may change the
			// model while a run spawns a child; New runs before the agent exists.
			ParentModel: func() (string, string) {
				if a == nil {
					return pc.Name + "/" + info.ID, thinking
				}
				m := a.Model()
				return m.ProviderName + "/" + m.ID, m.Thinking
			},
			ReadOnly: func() bool {
				if a == nil {
					return readOnly
				}
				return a.ReadOnly()
			},
			Hooks: runner,
			Codemode: func(l *session.Log, specs []core.ToolSpec) core.Tool {
				t := codemode.NewTool(s.scripts, l, remote)
				codemode.Declare(t, specs)
				return t
			},
			Resolve:    resolve,
			Inject:     func(source, text string, delivered func()) { a.InjectNotify(source, text, delivered) },
			Wake:       o.OnSubagent,
			Sink:       o.Sink,
			Event:      o.SubagentEvent,
			MaxRunning: 8,
			Edited: func(paths []string) {
				s.noteSubagentEdits(paths)
				if s.Gate != nil {
					s.Gate.Note(paths)
				}
			},
		})
		var workdir core.Workdir
		var carry func([]string) ([]string, []string)
		if cfg.Settings.ChangeDirectory {
			workdir, carry = s, s.carryWorkdir
		}
		s.Context = compact.New(compact.Options{
			Carry:       carry,
			Log:         log,
			Settings:    cfg.Settings.Context,
			Window:      func() int { return int(s.window.Load()) },
			System:      func() string { return system() },
			SystemParts: func() []prompt.Part { return systemParts },
			Specs:       ts.Specs,
			Hooks:       runner,
			Sink:        o.Sink,
		})
		extra := s.Context.Tools()
		if subagents {
			extra = slices.Concat(s.Subagents.Tools(), extra)
		}
		if cfg.Settings.ChangeDirectory {
			extra = append(extra, cwdtool.Tool{})
		}
		ts.Build(slices.DeleteFunc(slices.Clone(all), tools.ExplicitOnly), declare, extra)
		system = o.System
		if system == nil {
			// Built once, so the prompt prefix stays the same for the provider's cache.
			systemParts = prompt.Parts(src, skills)
			text := prompt.Text(systemParts)
			system = func() string { return text }
		}
		a = agent.New(agent.Options{
			Provider:     p,
			ProviderName: pc.Name,
			Model:        info.ID,
			Thinking:     thinking,
			System:       system,
			Tools:        ts.Tools(),
			Log:          log,
			Env:          core.ToolEnv{Cwd: cwd, Workdir: workdir, Blobs: log.Blobs(), Bash: cfg.Settings.Bash, Jobs: s.Jobs, User: o.User, Observe: s.Gate},
			Workdir:      workdir,
			Sink:         o.Sink,
			Hooks:        agentHooks,
			Context:      s.Context,
			Gate:         s.Gate,
			Resolve:      resolve,
			Mentions:     s.Subagents.Mentions,
			ReadOnly:     readOnly,
			Streak:       cfg.Settings.Nudges.Streak(),

			ContextWindow: s.requestWindow(info),
		})
		s.Agent = a
		s.Scheduler = &Scheduler{agent: a, subagents: s.Subagents}
		if fallback {
			a.Inject("cwd", "Working directory is now "+s.Dir()+".")
		}
		if reserve := cfg.Settings.Context.WithDefaults().ReserveTokens; info.ContextWindow <= reserve {
			warnings = append(warnings, fmt.Sprintf("model %s has a context window of %d tokens, not more than the compaction reserve of %d (context.reserveTokens); compaction will run before every request",
				s.Model, info.ContextWindow, reserve))
		}
		warnings = append(warnings, s.Subagents.Warnings()...)
		s.Warnings = warnings
	}
	if o.Host {
		s.prepare = func() { a = s.prepareHost(o, p, pc.Name, info, thinking, readOnly) }
	}
	if !o.Defer {
		s.Prepare()
	}
	return s, nil
}

// prepareHost builds an agent that offers the model the client's prompt and
// session recall only. It loads nothing from the workspace or home.
func (s *Session) prepareHost(o Options, p core.Provider, provider string, info config.ModelInfo, thinking string, readOnly bool) *agent.Agent {
	// Holds no definitions or tools; usage and scheduling expect a manager.
	s.Subagents = subagent.New(subagent.Options{Config: s.Config, ParentLog: s.Log})
	var snapshot func() []core.Tool
	s.Context = compact.New(compact.Options{
		Log:      s.Log,
		Settings: s.Config.Settings.Context,
		Window:   func() int { return int(s.window.Load()) },
		System:   o.System,
		Specs: func() []core.ToolSpec {
			var specs []core.ToolSpec
			for _, t := range snapshot() {
				specs = append(specs, t.Spec())
			}
			return specs
		},
		SpecsChange: true, // set_tools replaces the client's tools
		Sink:        o.Sink,
	})
	recall := s.Context.Tools()
	builtins := map[string]core.Tool{}
	for _, t := range recall {
		builtins[t.Spec().Name] = t
	}
	var remote codemode.Remote
	var resolve func(string) (core.Tool, bool)
	if o.HostMCP != nil {
		s.mcp, remote, resolve = o.HostMCP, o.HostMCP, o.HostMCP.Resolve
	}
	scripts := codemode.NewTool(codemode.New(), s.Log, remote)
	// mcp__ names stay with the remote: the session's MCP servers.
	codemode.Allow(scripts, func(name string) bool { return builtins[name] == nil && !strings.HasPrefix(name, "mcp__") })
	builtins["codemode"] = scripts
	snapshot = func() []core.Tool {
		if o.HostTools == nil {
			return recall
		}
		names, client := o.HostTools()
		tools := slices.Clone(client)
		for _, name := range names {
			if t := builtins[name]; t != nil {
				tools = append(tools, t)
			}
		}
		slices.SortFunc(tools, func(a, b core.Tool) int { return strings.Compare(a.Spec().Name, b.Spec().Name) })
		return tools
	}
	a := agent.New(agent.Options{
		Provider:      p,
		ProviderName:  provider,
		Model:         info.ID,
		Thinking:      thinking,
		System:        o.System,
		Snapshot:      snapshot,
		Resolve:       resolve,
		Log:           s.Log,
		Env:           core.ToolEnv{Cwd: s.dir, Blobs: s.Log.Blobs(), Jobs: s.Jobs, User: o.User},
		Sink:          o.Sink,
		Context:       s.Context,
		ReadOnly:      readOnly,
		NoFence:       true,
		Streak:        s.Config.Settings.Nudges.Streak(),
		ContextWindow: s.requestWindow(info),
	})
	s.Agent = a
	s.Scheduler = &Scheduler{agent: a, subagents: s.Subagents}
	return a
}

// mcpGuidance names the MCP servers by how the model reaches them.
func mcpGuidance(t *mcp.Tool, scripts bool) string {
	if t == nil {
		return ""
	}
	var lines []string
	if names := t.ServersWith(mcp.Codemode); scripts && len(names) > 0 {
		lines = append(lines, "MCP servers reached through codemode: "+strings.Join(names, ", ")+".")
	}
	return strings.Join(lines, "\n")
}

// withSearch swaps the built-in grep and find for the search tools.
func withSearch(all, search []core.Tool) []core.Tool {
	out := make([]core.Tool, 0, len(all)+len(search))
	for _, t := range all {
		if n := t.Spec().Name; n != "grep" && n != "find" {
			out = append(out, t)
		}
	}
	return append(out, search...)
}

// MCP is the tool of the session's MCP servers, or nil when mcp.json names
// none. It exists once Prepare has run.
func (s *Session) MCP() *mcp.Tool { return s.mcp }

// FileSearch is the fsearch client of the session, or nil when the built-in
// tools search. It exists once Prepare has run.
func (s *Session) FileSearch() *fsearch.Client { return s.search }

// Prepare finishes a session opened with Options.Defer: it loads the skills
// and agent definitions and builds the subagent manager, the context
// manager, the system prompt, and the agent. Later calls do nothing.
// It contacts no MCP server.
func (s *Session) Prepare() { s.prepareOnce.Do(s.prepare) }

// Prepared reports whether Prepare has run. It must not be called while
// another goroutine is in Prepare.
func (s *Session) Prepared() bool { return s.Agent != nil }

// Start runs the SessionStart hooks and queues the context they return, so
// that it is delivered with the next request. It returns when they finish or
// ctx ends.
func (s *Session) Start(ctx context.Context, source string) {
	ctx = core.WithCwd(ctx, s.Dir())
	if s.Hooks == nil {
		return
	}
	for _, text := range s.Hooks.SessionStart(ctx, source, s.Info.ID) {
		s.Agent.Inject("hook:SessionStart", text)
	}
}

// Close stops every subagent, runs the SessionEnd hooks, cancelled with
// ctx, then stops every background job. Only the first call does anything.
func (s *Session) Close(ctx context.Context, reason string) {
	ctx = core.WithCwd(ctx, s.Dir())
	s.closeOnce.Do(func() {
		if s.Subagents != nil {
			s.Subagents.Close()
		}
		if s.Hooks != nil {
			s.Hooks.SessionEnd(ctx, reason)
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { defer wg.Done(); s.Jobs.Close() }()
		if s.mcp != nil {
			wg.Add(1)
			go func() { defer wg.Done(); s.mcp.Close() }()
		}
		if s.search != nil {
			wg.Add(1)
			go func() { defer wg.Done(); s.search.Close() }()
		}
		wg.Wait()
	})
}

// Compact compacts the conversation now, with the model of the next request.
func (s *Session) Compact(ctx context.Context, instructions string) error {
	return s.Context.Compact(core.WithCwd(ctx, s.Dir()), s.Agent.Model(), instructions)
}

// Handoff asks the model for a handoff document, adds the last check result,
// and writes it as <session id>.handoff.md next to the session file.
func (s *Session) Handoff(ctx context.Context, instructions string) (path string, err error) {
	dir := s.Dir()
	s.editedMu.Lock()
	edited := make([]string, 0, len(s.subEdited))
	for _, p := range s.subEdited {
		if rel, err := filepath.Rel(dir, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			p = rel
		}
		edited = append(edited, p)
	}
	s.editedMu.Unlock()
	text, err := s.Context.Handoff(core.WithCwd(ctx, dir), s.Agent.Model(), instructions, edited)
	if err != nil {
		return "", err
	}
	text = strings.TrimRight(text, "\n") + "\n\n" + checkSection(s.Gate.Last()) + "\n"
	logDir := filepath.Dir(s.Log.Path())
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return "", err
	}
	path = filepath.Join(logDir, s.Log.ID()+".handoff.md")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (s *Session) noteSubagentEdits(paths []string) {
	s.editedMu.Lock()
	defer s.editedMu.Unlock()
	for _, p := range paths {
		if !slices.Contains(s.subEdited, p) {
			s.subEdited = append(s.subEdited, p)
		}
	}
}

// checkSection is the last gate result of the session as Markdown.
func checkSection(r check.Report) string {
	lines := []string{"## Last Check"}
	switch {
	case r.Result == "none" && r.Steps == "none":
		lines = append(lines, "- No check ran in this session.")
	case r.Command != "":
		lines = append(lines, fmt.Sprintf("- Check `%s`: %s", r.Command, r.Result))
	default:
		lines = append(lines, "- Check: "+r.Result)
	}
	if r.Steps != "none" {
		lines = append(lines, "- Plan steps: "+r.Steps)
		for _, step := range r.OpenSteps {
			lines = append(lines, "  - "+step)
		}
	}
	if r.FailedAttempts > 0 {
		lines = append(lines, fmt.Sprintf("- Failed attempts: %d", r.FailedAttempts))
	}
	return strings.Join(lines, "\n")
}

func newProvider(cfg *config.Config, pc config.ProviderConfig) (core.Provider, error) {
	if pc.API != "soma" {
		return nil, fmt.Errorf("provider %q uses api %q: axon only supports \"soma\" providers; configure upstreams in soma instead", pc.Name, pc.API)
	}
	return provider.New(cfg.Config, pc)
}

// savedThinking is the level last used with ref, else the configured default.
func savedThinking(cfg *config.Config, ref string) string {
	if t := config.LoadState(cfg.Root).Thinking[ref]; t != "" {
		return t
	}
	if cfg.Settings.DefaultThinking != "" {
		return cfg.Settings.DefaultThinking
	}
	return defaultThinking
}

func expandHome(dirs []string) []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return dirs
	}
	out := make([]string, len(dirs))
	for i, d := range dirs {
		if d == "~" || strings.HasPrefix(d, "~/") {
			d = filepath.Join(home, d[1:])
		}
		out[i] = d
	}
	return out
}

// Expand turns user input into what the model receives: a leading
// /<template> is expanded with its arguments, then /skill:<name> references
// are replaced by the skill's contents. Unknown skill names are returned.
// A host session returns text unchanged.
func (s *Session) Expand(text string) (string, []string) {
	if s.host {
		return text, nil
	}
	if name, args, ok := Command(text); ok {
		if t, ok := s.Template(name); ok {
			text = prompt.ExpandTemplate(t, args)
		}
	}
	return prompt.ExpandInlineSkills(text, s.Skills)
}

// Command splits "/name args" into its name and arguments.
func Command(text string) (name, args string, ok bool) {
	rest, ok := strings.CutPrefix(text, "/")
	if !ok {
		return "", "", false
	}
	if i := strings.IndexAny(rest, " \t\n"); i >= 0 {
		return rest[:i], rest[i+1:], rest[:i] != ""
	}
	return rest, "", rest != ""
}

// Template looks up a prompt template by name.
func (s *Session) Template(name string) (prompt.Template, bool) {
	for _, t := range s.Templates {
		if t.Name == name {
			return t, true
		}
	}
	return prompt.Template{}, false
}

// ModelConfig returns the current provider snapshot. Config retains the session's
// own settings and paths; rediscovery must not mutate maps used by active runs.
func (s *Session) ModelConfig() *config.Config {
	if cfg := s.modelConfig.Load(); cfg != nil {
		return cfg
	}
	return s.Config
}

// RefreshModels publishes a new snapshot only after discovery succeeds.
func (s *Session) RefreshModels() error {
	if s.isolated {
		return nil
	}
	cfg, err := config.LoadFresh()
	if err != nil {
		return err
	}
	if cfg.Config.Root != s.Config.Config.Root {
		return errors.New("the Soma connection changed; start a new session to use it")
	}
	s.modelConfig.Store(cfg)
	return nil
}

// Models lists every model: the enabled ones first, in their order, then
// the others.
func (s *Session) Models() []string {
	all := s.ModelConfig().ModelRefs()
	var refs []string
	for _, ref := range s.Config.Settings.EnabledModels {
		if slices.Contains(all, ref) && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	for _, ref := range all {
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// Levels lists the thinking levels the current model supports.
func (s *Session) Levels() []string {
	return s.Info.Levels()
}

func (s *Session) requestWindow(info config.ModelInfo) int {
	if s.snapshotContextWindow {
		return info.ContextWindow
	}
	return 0
}

// SetModel switches to ref from the next request, with the thinking level
// last used with it. The agent records the change in the session.
func (s *Session) SetModel(ref string) error {
	cfg := s.ModelConfig()
	pc, info, err := cfg.Model(ref)
	if err != nil {
		return err
	}
	p := s.providerOverride
	if p == nil {
		p, err = newProvider(cfg, pc)
		if err != nil {
			return err
		}
	}
	thinking := savedThinking(s.Config, ref)
	if s.isolated {
		thinking = info.Level(thinking)
	}
	s.Agent.SetModelSnapshot(agent.Model{Provider: p, ProviderName: pc.Name, ID: info.ID, Thinking: thinking, ContextWindow: s.requestWindow(info)})
	s.provider, s.providerName = p, pc.Name
	s.Model, s.Info, s.Thinking = pc.Name+"/"+info.ID, info, thinking
	s.window.Store(int64(info.ContextWindow))
	return nil
}

// SetThinking changes the level from the next request and remembers it for
// the current model.
func (s *Session) SetThinking(level string) error {
	s.Agent.SetModelSnapshot(agent.Model{Provider: s.provider, ProviderName: s.providerName, ID: s.Info.ID, Thinking: level, ContextWindow: s.requestWindow(s.Info)})
	s.Thinking = level
	return config.UpdateState(s.Config.Root, func(st *config.State) { st.Thinking[s.Model] = level })
}

// ResolveResume returns the path of the session log that resume names: "last"
// for the latest session of cwd, a path, or a session id.
func ResolveResume(root, cwd, resume string) (string, error) {
	switch {
	case resume == "last":
		p, ok := session.Latest(root, cwd)
		if !ok {
			return "", fmt.Errorf("no session to resume in %s", cwd)
		}
		return p, nil
	case strings.ContainsRune(resume, filepath.Separator) || strings.HasSuffix(resume, ".jsonl"):
		return resume, nil
	}
	p, ok := session.Find(root, cwd, resume)
	if !ok {
		return "", fmt.Errorf("no session with id %q", resume)
	}
	return p, nil
}

// openLog creates a new log for cwd, or opens the one resume names: "last"
// for the newest session of cwd, a path to a log file, or a session id.
func openLog(root, cwd, resume string, isolated bool) (*session.Log, bool, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if resume == "" {
		l := session.Create(root, cwd, "")
		if isolated {
			if err := storagePath(root, l.Path()); err != nil {
				return nil, false, err
			}
		}
		return l, false, nil
	}
	if isolated {
		if err := checkLookup(root, cwd, resume); err != nil {
			return nil, false, err
		}
	}
	path, err := ResolveResume(root, cwd, resume)
	if err != nil {
		return nil, false, err
	}
	if isolated {
		if err := storagePath(root, path); err != nil {
			return nil, false, err
		}
	}
	log, err := session.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("no session file %s", path)
	}
	if err != nil {
		return nil, false, err
	}
	if isolated {
		if !filepath.IsLocal(log.ID()) || filepath.Base(log.ID()) != log.ID() {
			return nil, false, errors.New("invalid session ID in header")
		}
		if err := storagePath(root, log.Blobs().Path("")); err != nil {
			return nil, false, err
		}
	}
	return log, true, nil
}

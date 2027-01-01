package subagent

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/compact"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/trace"
	"github.com/cheetahbyte/soma/pkg/provider"
)

// child is the record of one subagent. Every field is guarded by the
// manager's mutex. Once a run ends, agent and cancel are dropped and the
// conversation lives only in the session file at path.
type child struct {
	id, defName, display, description, path string
	model                                   string
	canDelegate                             bool

	*runState
	err         string
	started     time.Time
	ended       time.Time
	toolUses    int
	usage       core.Usage   // of this process's runs that ended
	log         *session.Log // while a run is live; its usage minus base is the run's
	base        core.Usage
	runText     string      // the last non-empty reply text of the live run
	result      string      // runText of the run that ended, cut to resultKeep bytes
	lastCall    *core.Block // the live run's tool call in progress; nil between calls
	noOutput    bool        // the last run produced no text
	maxTurns    int         // the live or last run's turn limit; 0 is unlimited
	pause       string      // pauseText of a run that ended at the turn limit
	agent       *agent.Agent
	delegates   *Manager
	yieldMu     sync.Mutex
	nestedWaits int
	yieldDone   chan struct{}
}

// usageNow is the usage of this process's runs, the live one included; the
// caller holds the manager's mutex.
func (c *child) usageNow() core.Usage {
	u := c.usage
	if c.log != nil {
		u.Add(c.runUsage())
	}
	return u
}

// runUsage is what the live run has used so far, summaries included.
func (c *child) runUsage() core.Usage {
	// Lock the leaf manager across reading the owner log and live leaves:
	// leaf completion moves usage between these in one critical section.
	if c.delegates != nil {
		c.delegates.mu.Lock()
		defer c.delegates.mu.Unlock()
	}
	u := c.log.Usage()
	u.Sub(c.base)
	if c.delegates != nil {
		for _, leaf := range c.delegates.children {
			if leaf.log != nil {
				u.Add(leaf.runUsage())
			}
		}
	}
	return u
}

type questionState uint8

const (
	questionPending questionState = iota
	questionDelivered
	questionSettled
)

type question struct {
	id, text string
	state    questionState
	reply    chan reply
}

func (q *question) deliver() {
	if q.state == questionPending {
		q.state = questionDelivered
	}
}

func (q *question) settle() bool {
	if q.state == questionSettled {
		return false
	}
	q.state = questionSettled
	return true
}

type reply struct {
	text    string
	isError bool
}

const (
	declineText    = "Your parent ended its turn without answering. Proceed on your best judgment and state the assumption you made in your final message."
	foregroundText = "Your parent cannot answer: it is waiting for this foreground run to finish. Proceed on your best judgment and state the assumption you made in your final message."
)

// launch is what a run needs besides its prompt.
type launch struct {
	def      Definition
	pc       config.ProviderConfig
	info     config.ModelInfo
	provider core.Provider
	thinking string
	maxTurns int
	log      *session.Log
	fence    *check.Fence
}

type spawnArgs struct {
	Prompt      string   `json:"prompt"`
	Description string   `json:"description"`
	Type        string   `json:"subagent_type"`
	Background  *bool    `json:"run_in_background"`
	Model       string   `json:"model"`
	Thinking    string   `json:"thinking"`
	MaxTurns    *float64 `json:"max_turns"`
	Resume      string   `json:"resume"`
	CanDelegate bool     `json:"can_delegate"`
}

func (a spawnArgs) background() bool { return a.Background == nil || *a.Background }

func (a spawnArgs) maxTurns() int {
	if a.MaxTurns == nil || *a.MaxTurns < 1 {
		return 0
	}
	return int(*a.MaxTurns)
}

func displayName(d Definition) string {
	if d.DisplayName != "" {
		return d.DisplayName
	}
	return d.Name
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

var errClosed = core.ErrorResult("The session is ending; no subagent can be started.")

func (m *Manager) spawn(ctx context.Context, a spawnArgs, dir string) core.ToolResult {
	if m.owner != nil {
		if a.CanDelegate {
			return core.ErrorResult("Workers cannot delegate.")
		}
		if a.Background != nil && *a.Background {
			return core.ErrorResult("Delegated leaves must run in the foreground.")
		}
		foreground := false
		a.Background = &foreground
		leave := m.yieldParent(ctx)
		defer leave()
	}
	return m.spawnRun(ctx, a, dir)
}

func (m *Manager) spawnRun(ctx context.Context, a spawnArgs, dir string) core.ToolResult {
	if a.Resume != "" {
		return m.resume(ctx, a)
	}
	if m.isClosed() {
		return errClosed
	}
	def, ok := m.lookup(a.Type, true)
	note := ""
	if !ok {
		gp, found := m.lookup("general-purpose", true)
		if !found {
			names := strings.Join(m.enabledNames(), ", ")
			if names == "" {
				names = "(none)"
			}
			return core.ErrorResult(`Unknown or disabled agent type: "` + a.Type + `". Available: ` + names + ".")
		}
		def, note = gp, `Note: Unknown agent type "`+a.Type+`" — using general-purpose.`+"\n\n"
	}
	l, modelNote, failure := m.resolve(def, a.Model, a.Thinking, a.CanDelegate)
	if failure != "" {
		return core.ErrorResult(failure)
	}
	note += modelNote
	l.maxTurns = def.MaxTurns
	if n := a.maxTurns(); n > 0 {
		l.maxTurns = n
	}
	l.log = session.Create(m.o.Config.Root, dir, m.o.ParentLog.ID())
	if err := l.log.Append(session.Entry{Kind: session.KindSubagent, Source: def.Name, Text: a.Description, CanDelegate: a.CanDelegate}); err != nil {
		return core.ErrorResult("Could not create the subagent's session: " + err.Error())
	}
	c := &child{id: l.log.ID(), defName: def.Name, display: displayName(def), description: a.Description, path: l.log.Path(), canDelegate: a.CanDelegate}
	run, queued, ok := m.start(ctx, c, l, a.Prompt, a.background())
	if !ok {
		return errClosed
	}
	if a.background() {
		verb := "started"
		if queued {
			verb = "queued"
		}
		var b strings.Builder
		b.WriteString(note + "Agent " + verb + " in background.\n")
		b.WriteString("Agent ID: " + c.id + "\nName: " + m.nick(c.id) + "\nType: " + c.display + "\nDescription: " + c.description + "\nOutput file: " + c.path + "\n")
		if queued {
			fmt.Fprintf(&b, "Position: queued (max %d concurrent)\n", m.o.MaxRunning)
		}
		b.WriteString("\nYou will be notified when this agent completes.\n" +
			"Use get_subagent_result to retrieve full results, or steer_subagent to send it messages.\n" +
			"Do not duplicate this agent's work.")
		return core.TextResult(b.String())
	}
	final, v := m.awaitForeground(ctx, run)
	if v.status == statusError {
		return core.ErrorResult(note + "Agent failed: " + v.err + partialSuffix(final))
	}
	return core.TextResult(foregroundResult(note, final, v))
}

// foregroundResult is the result of a foreground run that did not fail.
func foregroundResult(note, final string, v view) string {
	stats := []string{fmt.Sprintf("%d tool uses", v.toolUses)}
	if t := formatTokens(v.usage); t != "" {
		stats = append(stats, t)
	}
	verb := "completed"
	if v.status == statusPaused {
		verb = "paused"
	}
	return fmt.Sprintf("%sAgent %s in %s (%s)%s.\n\n%s%s",
		note, verb, formatDuration(v), strings.Join(stats, ", "), foregroundNote(v.status), orNoOutput(final), pauseSuffix(v.pause))
}

// pauseText lists what a run that paused at the turn limit leaves for the
// parent: the changed files, the dropped steering messages, and the call
// that continues it.
func (m *Manager) pauseText(c *child, dir string, edited []string, counts map[string][2]int, steering int) string {
	m.mu.Lock()
	id, description, defName, maxTurns := c.id, c.description, c.defName, c.maxTurns
	m.mu.Unlock()
	var b strings.Builder
	b.WriteString("Files changed by edit and write calls:\n")
	if len(edited) == 0 {
		b.WriteString("- none\n")
	}
	for _, p := range edited {
		shown := p
		if rel, err := filepath.Rel(dir, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			shown = rel
		}
		if n, ok := counts[p]; ok {
			fmt.Fprintf(&b, "- %s (+%d -%d)\n", shown, n[0], n[1])
		} else {
			b.WriteString("- " + shown + "\n")
		}
	}
	b.WriteString("Changes made through bash are not listed.\n")
	switch steering {
	case 0:
	case 1:
		b.WriteString("1 queued steering message was dropped; repeat it in the resume prompt.\n")
	default:
		fmt.Fprintf(&b, "%d queued steering messages were dropped; repeat them in the resume prompt.\n", steering)
	}
	call, _ := json.Marshal(struct {
		Resume      string `json:"resume"`
		Prompt      string `json:"prompt"`
		Description string `json:"description"`
		Type        string `json:"subagent_type"`
		MaxTurns    int    `json:"max_turns"`
	}{id, "Continue where you left off.", description, defName, maxTurns})
	b.WriteString("\nThe agent paused at its turn limit of " + fmt.Sprint(maxTurns) + " turns; its task is unfinished. To continue it, call:\nAgent(" + string(call) + ")")
	return b.String()
}

func pauseSuffix(pause string) string {
	if pause == "" {
		return ""
	}
	return "\n\n" + pause
}

// resolve picks a new child's model: call, definition, role default, then
// parent's current model. An unavailable definition or role default falls
// through. Explicit call models use modelMatches when not found exactly.
func (m *Manager) resolve(def Definition, callModel, callThinking string, canDelegate bool) (l launch, note, failure string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	ref, parentThinking := m.o.ParentModel()
	cfg := m.modelConfig()
	switch {
	case callModel != "":
		if _, _, err := cfg.Model(callModel); err != nil {
			refs := cfg.ModelRefs()
			matched, alias := modelMatches(refs, callModel)
			if len(matched) != 1 {
				return launch{}, "", modelNotFound(callModel, matched, refs)
			}
			if !alias {
				note = `Note: Model "` + callModel + `" not found — using "` + matched[0] + `".` + "\n\n"
			}
			callModel = matched[0]
		}
		ref = callModel
	default:
		configured := ""
		if m.o.Config != nil {
			if canDelegate && m.owner == nil {
				configured = m.o.Config.Settings.DefaultLeadModel
			} else {
				configured = m.o.Config.Settings.DefaultWorkerModel
			}
		}
		for _, candidate := range []string{def.Model, configured} {
			if candidate == "" {
				continue
			}
			hasList, listed := cfg.Listed(candidate)
			if _, _, err := cfg.Model(candidate); err == nil && (listed || !hasList) {
				ref = candidate
				break
			}
		}
	}
	thinking := callThinking
	if thinking == "" {
		thinking = def.Thinking
	}
	if thinking == "" {
		thinking = parentThinking
	}
	l, failure = model(cfg, def, ref, thinking)
	return l, note, failure
}

// maxModelChoices bounds the models a not-found error lists.
const maxModelChoices = 40

// modelMatches prefers exact IDs, then bare family aliases, then the
// existing case-insensitive substring matches.
func modelMatches(refs []string, query string) (matches []string, alias bool) {
	id := query
	if _, rest, ok := strings.Cut(query, "/"); ok && rest != "" {
		id = rest
	}
	var exact, loose []string
	lq, lid := strings.ToLower(query), strings.ToLower(id)
	for _, r := range refs {
		_, rid, _ := strings.Cut(r, "/")
		lr, lrid := strings.ToLower(r), strings.ToLower(rid)
		switch {
		case rid == id:
			exact = append(exact, r)
		case strings.Contains(lrid, lid) || strings.Contains(lr, lq):
			loose = append(loose, r)
		}
	}
	if len(exact) > 0 {
		return exact, false
	}
	if !strings.Contains(query, "/") {
		if latest := latestFamilyModel(loose, lid); latest != "" {
			return []string{latest}, true
		}
	}
	return loose, false
}

// Catalog IDs put the version before or after the family (gpt-6.2-sol, claude-opus-4-6).
var modelVersion = regexp.MustCompile(`^(.+?)-([0-9]+(?:[.-][0-9]+)*)$`)

func familyVersion(id, family string) (series, version string) {
	if family == "" || family[0] < 'a' || family[0] > 'z' {
		return "", ""
	}
	stem, suffix := strings.CutSuffix(id, "-"+family)
	parts := modelVersion.FindStringSubmatch(stem)
	if parts == nil {
		return "", ""
	}
	if suffix {
		return parts[1], parts[2]
	}
	if prefix, ok := strings.CutSuffix(parts[1], "-"+family); ok {
		return prefix, parts[2]
	}
	return "", ""
}

func latestFamilyModel(refs []string, family string) string {
	var latest, provider, series string
	var newest []uint64
	tied := false
	for _, ref := range refs {
		p, id, _ := strings.Cut(ref, "/")
		id = strings.ToLower(id)
		if id == family {
			// Do not let an alias override a case-insensitive full ID match.
			return ""
		}
		prefix, raw := familyVersion(id, family)
		if raw == "" {
			continue
		}
		if latest != "" && (p != provider || prefix != series) {
			return "" // Versions are comparable only within one provider and series.
		}
		var version []uint64
		for _, component := range strings.Split(strings.ReplaceAll(raw, "-", "."), ".") {
			n, err := strconv.ParseUint(component, 10, 64)
			if err != nil {
				return ""
			}
			version = append(version, n)
		}
		for len(version) > 1 && version[len(version)-1] == 0 {
			version = version[:len(version)-1]
		}
		switch cmp := slices.Compare(version, newest); {
		case cmp > 0:
			latest, provider, series, newest, tied = ref, p, prefix, version, false
		case cmp == 0 && ref != latest:
			tied = true
		}
	}
	if tied {
		return ""
	}
	return latest
}

func modelNotFound(ref string, matched, refs []string) string {
	msg := `Model not found: "` + ref + `".`
	switch {
	case len(matched) > 1:
		return msg + " Several models match; use one of: " + strings.Join(matched, ", ") + "."
	case len(refs) == 0:
		return msg
	case len(refs) > maxModelChoices:
		return msg + " Available (first " + fmt.Sprint(maxModelChoices) + "): " + strings.Join(refs[:maxModelChoices], ", ") + "."
	}
	return msg + " Available: " + strings.Join(refs, ", ") + "."
}

func (m *Manager) modelConfig() *config.Config {
	if m.o.ModelConfig != nil {
		return m.o.ModelConfig()
	}
	return m.o.Config
}

func model(cfg *config.Config, def Definition, ref, thinking string) (launch, string) {
	pc, info, err := cfg.Model(ref)
	if err != nil {
		return launch{}, err.Error()
	}
	if pc.API != "soma" {
		return launch{}, fmt.Sprintf("provider %q uses api %q: axon only supports \"soma\" providers; configure upstreams in soma instead", pc.Name, pc.API)
	}
	p, err := provider.New(cfg.Config, pc)
	if err != nil {
		return launch{}, err.Error()
	}
	return launch{def: def, pc: pc, info: info, provider: p, thinking: info.Level(thinking)}, ""
}

func (m *Manager) resume(ctx context.Context, a spawnArgs) core.ToolResult { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if m.owner != nil {
		if a.CanDelegate {
			return core.ErrorResult("Workers cannot delegate.")
		}
		if a.Background != nil && *a.Background {
			return core.ErrorResult("Delegated leaves must run in the foreground.")
		}
		foreground := false
		a.Background = &foreground
	}
	id := a.Resume
	notFound := core.ErrorResult(`Agent not found: "` + id + `". It may have been cleaned up.`)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errClosed
	}
	c := m.children[id]
	if c != nil && live(c.status) || m.resuming[id] {
		status := statusRunning
		if c != nil && live(c.status) {
			status = c.status
		}
		m.mu.Unlock()
		return core.ErrorResult(`Agent "` + id + `" is still ` + string(status) + ` — it can only be resumed once its current run finishes.` + "\n" +
			"Use steer_subagent to send it a message mid-run, or wait for its completion notification.")
	}
	m.resuming[id] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.resuming, id)
		m.mu.Unlock()
	}()

	var path, defName, description string
	var canDelegate bool
	if c != nil {
		path, defName, description = c.path, c.defName, c.description
		canDelegate = c.canDelegate
	} else {
		p, ok := session.Find(m.o.Config.Root, "", id)
		if !ok {
			return notFound
		}
		e, ok, err := session.FindEntry(p, session.KindSubagent)
		if err != nil || !ok {
			return notFound
		}
		path, defName, description = p, e.Source, e.Text
		canDelegate = e.CanDelegate
	}
	log, err := session.Open(path)
	if err != nil {
		return core.ErrorResult(`Failed to resume agent "` + id + `": ` + err.Error())
	}
	if log.Parent() != m.o.ParentLog.ID() {
		return notFound
	}
	def, ok := m.lookup(defName, false)
	if !ok {
		def, ok = m.lookup("general-purpose", false)
	}
	if !ok {
		return core.ErrorResult(`Agent "` + id + `" cannot be resumed — its agent type "` + defName + `" is no longer defined.`)
	}
	ref, thinking := m.o.ParentModel()
	if p, mdl, t, ok := log.Model(); ok {
		ref, thinking = p+"/"+mdl, t
	}
	if a.Model != "" {
		ref = a.Model
	}
	if a.Thinking != "" {
		thinking = a.Thinking
	}
	l, failure := model(m.modelConfig(), def, ref, thinking)
	if failure != "" {
		return core.ErrorResult(`Agent "` + id + `" cannot be resumed — ` + failure + ".")
	}
	l.log = log
	l.fence = logFence(log)
	l.maxTurns = def.MaxTurns
	if n := a.maxTurns(); n > 0 {
		l.maxTurns = n
	}
	if c == nil {
		c = &child{id: id, defName: def.Name, display: displayName(def), description: description, path: path, canDelegate: canDelegate}
	}
	run, queued, ok := m.start(ctx, c, l, a.Prompt, a.background())
	if !ok {
		return errClosed
	}
	if a.background() {
		verb := "resumed"
		if queued {
			verb = "queued"
		}
		var b strings.Builder
		b.WriteString("Agent " + verb + " in background.\nAgent ID: " + id + "\nName: " + m.nick(id) + "\nType: " + c.defName + "\nOutput file: " + c.path + "\n")
		if queued {
			fmt.Fprintf(&b, "Position: queued (max %d concurrent)\n", m.o.MaxRunning)
		}
		b.WriteString("\nYou will be notified when this agent completes.\n" +
			"Use get_subagent_result to retrieve full results, or steer_subagent to send it messages.")
		return core.TextResult(b.String())
	}
	final, v := m.awaitForeground(ctx, run)
	if v.status == statusError {
		return core.ErrorResult("Agent failed: " + v.err + partialSuffix(final))
	}
	if v.status == statusPaused {
		return core.TextResult(foregroundResult("", final, v))
	}
	return core.TextResult(orNoOutput(final))
}

// start registers c as live with a new agent and starts its goroutine. It
// reports whether the child waits for a slot, and false when the session is
// closing.
func (m *Manager) start(parentCtx context.Context, c *child, l launch, prompt string, background bool) (run *runState, queued, ok bool) {
	runCtx, cancel := context.WithCancel(m.ctx)
	if tc, ok := trace.FromContext(parentCtx); ok {
		runCtx = trace.WithContext(runCtx, tc)
	}
	a := m.newAgent(c, l, background)
	if nested := c.delegates; nested != nil {
		// Capture this run's manager: a resume may replace c.delegates.
		stop := context.AfterFunc(runCtx, nested.cancel)
		oldCancel := cancel
		cancel = func() { stop(); nested.cancel(); oldCancel() }
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return nil, false, false
	}
	queued = c.begin(m.slots, !background)
	c.agent, c.cancel, c.background, c.ctx = a, cancel, background, runCtx
	c.log, c.base = l.log, l.log.Usage()
	c.err, c.started, c.ended = "", time.Now(), time.Time{}
	c.runText, c.noOutput = "", false
	c.result, c.lastCall = "", nil
	c.maxTurns, c.pause = l.maxTurns, ""
	c.model = l.info.ID
	run = c.runState
	m.children[c.id] = c
	m.active++
	m.wg.Add(1)
	m.mu.Unlock()
	go m.run(runCtx, c, a, prompt)
	// The session redraws its subagents count; Wakes needs no wake for a start.
	if m.o.Wake != nil {
		m.o.Wake()
	}
	return run, queued, true
}

func (m *Manager) newAgent(c *child, l launch, background bool) *agent.Agent {
	system := m.childPrompt(l.def, l.log.Cwd())
	sink := childSink{m: m, c: c, prefix: displayName(l.def) + " " + c.id[:min(8, len(c.id))] + ": "}
	var ts agent.Toolset
	cm := compact.New(compact.Options{
		Log:      l.log,
		Settings: m.o.Config.Settings.Context,
		Window:   func() int { return l.info.ContextWindow },
		System:   func() string { return system },
		Specs:    ts.Specs,
		Sink:     sink,
	})
	base := m.selectTools(l.def)
	scope := slices.Clone(base)
	var declare func([]core.ToolSpec) core.Tool
	// The child gets its own codemode tool, whose host sees the child's tools and store.
	if i := slices.IndexFunc(base, func(t core.Tool) bool { return t.Spec().Name == "codemode" }); i >= 0 && m.o.Codemode != nil {
		base = slices.Delete(base, i, i+1)
		declare = func(specs []core.ToolSpec) core.Tool { return m.o.Codemode(l.log, specs) }
	}
	extra := cm.Tools()
	if background {
		extra = append(extra, askParentTool{m: m, c: c})
	}
	if c.canDelegate && m.owner == nil {
		nested := m.delegation(c, l, scope, system)
		// After delegation captured the base prompt: workers never inherit the role.
		system += "\n\n" + leadAgentContext
		extra = append(extra, nested.Tools()...)
	}
	ts.Build(base, declare, extra)
	streak := 0
	if ts.WritesFiles() {
		streak = m.o.Config.Settings.Nudges.Streak()
	}
	return agent.New(agent.Options{
		Provider:     l.provider,
		ProviderName: l.pc.Name,
		Model:        l.info.ID,
		Thinking:     l.thinking,
		System:       func() string { return system },
		Tools:        ts.Tools(),
		Log:          l.log,
		Env:          core.ToolEnv{Cwd: l.log.Cwd(), Blobs: l.log.Blobs(), Bash: m.o.Config.Settings.Bash, Observe: core.WithOrigin(m.o.Observe, core.OriginSubagent)},
		Sink:         sink,
		Hooks:        m.o.Hooks.ForSubagent(c.id, l.def.Name),
		Context:      cm,
		MaxTurns:     l.maxTurns,
		Resolve:      m.o.Resolve,
		ReadOnly:     m.o.ReadOnly != nil && m.o.ReadOnly(),
		Fence:        m.inheritedFence(l.fence),
		NoFence:      m.owner != nil && m.inheritedFence(nil) != nil,
		Streak:       streak,
		TraceAttrs: []trace.Attr{
			trace.String(trace.AttrAxonSubagentID, c.id),
			trace.String(trace.AttrAxonSubagentName, c.defName),
		},
	})
}

// logFence is the fence of a child log's first user message, its Agent
// prompt, since a resume prompt names no task.
func logFence(log *session.Log) *check.Fence {
	e, ok, err := session.FindEntry(log.Path(), session.KindMessage)
	if err != nil || !ok || e.Message == nil || e.Message.Role != core.RoleUser {
		return nil
	}
	plan, task, ok := check.PromptReference(e.Message.Text(), log.Cwd())
	if !ok {
		return nil
	}
	f, _ := check.LoadFence(plan, task)
	return f
}

// childSink tracks a child's tools and last reply, and forwards raw events
// or, by default, prefixes notices and retries with the child's name.
type childSink struct {
	m      *Manager
	c      *child
	prefix string
}

func (s childSink) Emit(e core.Event) {
	switch e.Kind {
	case core.EvToolStart:
		s.m.mu.Lock()
		s.c.toolUses++
		if e.Parent == "" {
			s.c.lastCall = e.Call
		}
		s.m.mu.Unlock()
		s.m.wakeUI()
	case core.EvToolEnd:
		if e.Parent == "" {
			s.m.mu.Lock()
			s.c.lastCall = nil
			s.m.mu.Unlock()
			s.m.wakeUI()
		}
	case core.EvAssistant:
		if t := lastText(e.Message); t != "" {
			s.m.mu.Lock()
			s.c.runText = t
			s.m.mu.Unlock()
		}
	case core.EvRunStart, core.EvDelta, core.EvRetry, core.EvNotice, core.EvRunEnd, core.EvCheckStart, core.EvCheckEnd, core.EvDelivered:
		// Other events do not update the child summary.
	}
	if s.m.o.Event != nil {
		s.m.o.Event(s.c.id, e)
	} else if s.m.o.Sink != nil && (e.Kind == core.EvNotice || e.Kind == core.EvRetry) {
		s.m.o.Sink.Emit(core.Event{Kind: e.Kind, Text: s.prefix + e.Text})
	}
}

func (m *Manager) run(ctx context.Context, c *child, a *agent.Agent, prompt string) {
	defer m.wg.Done()
	m.mu.Lock()
	holds := c.status == statusRunning
	m.mu.Unlock()
	var err error
	if !holds {
		if err = m.slots.acquire(ctx); err == nil {
			m.mu.Lock()
			c.acquired()
			m.mu.Unlock()
		}
	}
	if err == nil {
		err = a.Run(ctx, core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: prompt}}})
	}
	m.finish(ctx, c, a, err)
}

// finish records the end of a run in one critical section: the status, then
// the result for a waiter or the notification for the parent, then the lower
// count, so whoever sees the count drop also sees the notification queued.
func (m *Manager) finish(ctx context.Context, c *child, a *agent.Agent, runErr error) {
	if c.delegates != nil {
		c.delegates.Close()
	}
	status := statusCompleted
	switch {
	case errors.Is(runErr, agent.ErrTurnLimit):
		status = statusPaused
	case runErr == nil:
	case ctx.Err() != nil:
		status = statusStopped
	default:
		status = statusError
	}
	edited, counts := a.Edited(), a.LineCounts()
	if m.o.Edited != nil {
		m.o.Edited(edited)
	}
	// Detached under the lock with the count, so steer_subagent rejects what
	// would arrive after the count instead of reporting it sent.
	m.mu.Lock()
	steering, _ := a.PendingCounts()
	c.agent = nil
	dir := c.log.Cwd()
	m.mu.Unlock()
	pause := ""
	if status == statusPaused {
		pause = m.pauseText(c, dir, edited, counts, steering)
	}
	m.mu.Lock()
	c.pause = pause
	final := c.runText
	c.runText = ""
	c.result, c.lastCall = cutBytes(final, resultKeep), nil
	c.ended, c.err = time.Now(), ""
	if status == statusError {
		c.err = runErr.Error()
	}
	cancel := c.cancel
	run := c.runUsage()
	c.usage.Add(run)
	c.agent, c.cancel, c.log, c.ctx = nil, nil, nil, nil
	recordErr := m.o.ParentLog.Append(session.Entry{Kind: session.KindSubagent, Source: c.defName, Text: c.description, Child: c.id, Usage: &run})
	c.noOutput = final == ""
	if c.end(m.slots, status, final) && c.background {
		m.o.Inject("subagent", m.notification(c.completion, final), nil)
	}
	m.active--
	c.broadcast()
	m.mu.Unlock()

	cancel()
	if recordErr != nil {
		m.notice("Could not record the usage of agent " + c.id + " in the session: " + recordErr.Error())
	}
	m.notice(`Agent "` + c.description + `" ` + string(status) + ".")
	m.signal()
}

// lastText is the trimmed text of an assistant message; "" for none.
func lastText(m *core.Message) string {
	if m == nil || m.Role != core.RoleAssistant {
		return ""
	}
	return strings.TrimSpace(m.Text())
}

// view is a copy of a record's fields for formatting outside the mutex.
type view struct {
	id, display, description, path string
	status                         runStatus
	err                            string
	toolUses                       int
	usage                          core.Usage
	started, ended                 time.Time
	noOutput                       bool
	pause                          string
	question                       *question // a copy of id and text
}

func (c *child) view() view {
	v := view{status: c.status, err: c.err, toolUses: c.toolUses, usage: c.usageNow(), started: c.started, ended: c.ended,
		noOutput: c.noOutput, path: c.path, display: c.display, description: c.description, id: c.id, pause: c.pause}
	if c.question != nil {
		v.question = &question{id: c.question.id, text: c.question.text}
	}
	return v
}

// awaitForeground waits for a foreground child counted in waiters. When the
// call is cancelled the child is stopped, and the call still waits for its end.
func (m *Manager) awaitForeground(ctx context.Context, run *runState) (string, view) {
	done := ctx.Done()
	for {
		m.mu.Lock()
		if !live(run.status) {
			final, held := run.take()
			v := run.completion
			m.mu.Unlock()
			if !held && !v.noOutput {
				final = readFinal(v.path)
			}
			return final, v
		}
		ch := run.changed
		m.mu.Unlock()
		select {
		case <-ch:
		case <-done:
			done = nil
			m.mu.Lock()
			run.stop()
			m.mu.Unlock()
		}
	}
}

// readFinal returns the text of the last assistant message in the log at
// path, reading it line by line.
func readFinal(path string) string {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(f)
	final := ""
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && strings.Contains(string(line[:min(len(line), 64)]), `"kind":"message"`) {
			var e session.Entry
			if json.Unmarshal(line, &e) == nil && e.Message != nil && e.Message.Role == core.RoleAssistant {
				if t := strings.TrimSpace(e.Message.Text()); t != "" {
					final = t
				}
			}
		}
		if err != nil {
			return final
		}
	}
}

func newQuestionID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// settleLocked removes q from the pending questions and sends r to the
// child; the caller holds the mutex.
func (m *Manager) settleLocked(id string, q *question, r reply) {
	if q.settle() {
		delete(m.questions, id)
		m.settled[id] = true
		q.reply <- r
	}
}

func (m *Manager) delivered(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if q := m.questions[id]; q != nil {
		q.deliver()
	}
}

func questionText(q *question, c *child) string {
	from := c.display
	if c.description != "" {
		from += " (" + c.description + ")"
	}
	return "A child agent asked you a question and is blocked waiting for your answer.\n\n" +
		"Question ID: " + q.id + "\n" +
		"From: " + from + "\n" +
		"Question: " + q.text + "\n\n" +
		`Answer with the answer_subagent_question tool — question_id "` + q.id + `", answer "<your answer>".`
}

// ask is ask_parent for child c: it queues the question on the parent,
// gives up c's slot while it waits, and takes one again afterwards.
func (m *Manager) ask(ctx context.Context, c *child, text string) core.ToolResult {
	if strings.TrimSpace(text) == "" {
		return core.ErrorResult("Question must not be empty or whitespace-only.")
	}
	m.mu.Lock()
	switch {
	case !c.background:
		m.mu.Unlock()
		return core.ErrorResult(foregroundText)
	case c.question != nil:
		m.mu.Unlock()
		return core.ErrorResult(`Agent "` + c.id + `" already has a pending question for its parent`)
	case m.closed || ctx.Err() != nil:
		m.mu.Unlock()
		return core.ErrorResult(session.AbortedText)
	}
	q := &question{id: newQuestionID(), text: text, state: questionPending, reply: make(chan reply, 1)}
	c.question = q
	m.questions[q.id] = q
	c.asked(m.slots)
	c.broadcast()
	m.o.Inject("subagent", questionText(q, c), func() { m.delivered(q.id) })
	m.mu.Unlock()
	m.notice(`Agent "` + c.description + `" asked a question.`)
	m.signal()

	var r reply
	select {
	case r = <-q.reply:
	case <-ctx.Done():
		r = reply{text: session.AbortedText, isError: true}
	}
	m.mu.Lock()
	if m.questions[q.id] == q {
		q.settle()
		delete(m.questions, q.id)
		m.settled[q.id] = true
	}
	c.question = nil
	wait := c.answered(m.slots, ctx.Err() == nil)
	m.mu.Unlock()
	if wait {
		if err := m.slots.acquire(ctx); err != nil {
			return core.ErrorResult(session.AbortedText)
		}
		m.mu.Lock()
		c.acquired()
		m.mu.Unlock()
	}
	if ctx.Err() != nil {
		return core.ErrorResult(session.AbortedText)
	}
	if r.isError {
		return core.ErrorResult(r.text)
	}
	return core.TextResult(r.text)
}

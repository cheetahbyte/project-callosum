package subagent

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/hooks"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools"
)

// Options configures the subagent manager and its parent-session integration.
type Options struct {
	Observe      core.Observer // session observer; nil when none
	Config       *config.Config
	ModelConfig  func() *config.Config // optional live provider snapshot
	Cwd          string
	ParentLog    *session.Log // the parent's session; a child's run is recorded in it when it ends
	Sources      prompt.Sources
	Skills       []prompt.Skill
	Tools        []core.Tool // every registered tool; the manager selects a child's
	Definitions  []Definition
	ParentSystem func() string // the parent's system prompt
	ParentModel  func() (ref, thinking string)
	// ReadOnly is the parent's current mode, which a child run takes when it
	// starts, at spawn and at resume; nil: off.
	ReadOnly func() bool
	Hooks    *hooks.Runner // nil: none
	// Codemode builds the codemode tool of one child, bound to the child's log and
	// declaring the given tools; nil when the session does not offer codemode.
	Codemode func(log *session.Log, specs []core.ToolSpec) core.Tool
	// Resolve is agent.Options.Resolve of every child; may be nil.
	Resolve func(name string) (core.Tool, bool)
	// Inject queues text on the parent agent; delivered runs once it is in the parent's log.
	Inject func(source, text string, delivered func())
	Wake   func()    // called after every child start and end, tool call start and end, queued question, and decline; may be nil
	Sink   core.Sink // notices for the user; may be nil
	// Event receives raw child events instead of summaries on Sink. It may be called concurrently.
	Event      func(subagentID string, e core.Event)
	MaxRunning int // 8
	// Edited receives the paths a child's edit and write calls changed in a
	// run, before the run stops counting as running; may be nil.
	Edited func(paths []string)
}

type runStatus string

const (
	statusQueued    runStatus = "queued"
	statusRunning   runStatus = "running"
	statusWaiting   runStatus = "waiting"
	statusCompleted runStatus = "completed"
	statusPaused    runStatus = "paused"
	statusStopped   runStatus = "stopped"
	statusError     runStatus = "error"
)

// live reports whether a child with status s is queued, running, or waiting.
func live(s runStatus) bool {
	return s == statusQueued || s == statusRunning || s == statusWaiting
}

var defaultTools = []string{"bash", "edit", "grep", "find", "image"}

// Delegation tools are bound separately to opted-in leads; noChildTools
// need a user or would notify the root parent.
var (
	parentTools  = map[string]bool{"Agent": true, "get_subagent_result": true, "steer_subagent": true, "answer_subagent_question": true, "stop_subagent": true}
	noChildTools = map[string]bool{"ask_user_question": true, "task_stop": true, "task_output": true}
	alwaysTools  = map[string]bool{"ask_parent": true, "context_recall": true}
)

// Manager tracks and coordinates subagents for a session.
type Manager struct {
	o          Options
	owner      *child // non-nil for a lead's foreground-only leaf manager
	parent     *Manager
	childTools map[string]core.Tool // the tools a subagent may have, by name
	warnings   []string
	tools      []core.Tool
	slots      *slots
	ctx        context.Context // cancelled by Close; every child's context derives from it
	cancel     context.CancelFunc
	wake       chan struct{} // see Wakes; buffer of one
	wg         sync.WaitGroup

	mu        sync.Mutex
	closed    bool
	children  map[string]*child
	active    int // children queued, running, or waiting
	resuming  map[string]bool
	questions map[string]*question // pending, by id
	settled   map[string]bool      // ids of answered, declined, or abandoned questions
}

// New creates a subagent manager with the given options.
func New(o Options) *Manager { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if o.MaxRunning <= 0 {
		o.MaxRunning = 8
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		o:          o,
		childTools: map[string]core.Tool{},
		slots:      newSlots(o.MaxRunning),
		ctx:        ctx,
		cancel:     cancel,
		wake:       make(chan struct{}, 1),
		children:   map[string]*child{},
		resuming:   map[string]bool{},
		questions:  map[string]*question{},
		settled:    map[string]bool{},
	}
	for _, t := range o.Tools {
		name := t.Spec().Name
		if !parentTools[name] && !noChildTools[name] && !alwaysTools[name] {
			m.childTools[name] = t
		}
	}
	parentRef := ""
	if o.ParentModel != nil {
		parentRef, _ = o.ParentModel()
	}
	for _, d := range o.Definitions {
		if !d.Enabled {
			continue
		}
		for _, name := range d.Tools {
			if _, ok := m.childTools[name]; !ok && name != "*" && !alwaysTools[name] {
				m.warnings = append(m.warnings, fmt.Sprintf("agent %q: tool %q is not available to subagents", d.Name, name))
			}
		}
		if d.SkillsMode == agentdef.SkillsList {
			for _, name := range d.Skills {
				if !slices.ContainsFunc(o.Skills, func(sk prompt.Skill) bool { return sk.Name == name }) {
					m.warnings = append(m.warnings, fmt.Sprintf("agent %q: skill %q is not among the session's skills", d.Name, name))
				}
			}
		}
		if d.Model != "" && o.Config != nil {
			if _, _, err := o.Config.Model(d.Model); err != nil {
				m.warnings = append(m.warnings, fmt.Sprintf("agent %q: model %q is not configured; using %s", d.Name, d.Model, parentRef))
			} else if hasList, listed := o.Config.Listed(d.Model); hasList && !listed {
				provider, _, _ := strings.Cut(d.Model, "/")
				m.warnings = append(m.warnings, fmt.Sprintf("agent %q: model %q is not in the model list of provider %q; using %s", d.Name, d.Model, provider, parentRef))
			}
		}
	}
	m.tools = []core.Tool{agentTool{m, m.agentSpec()}, resultTool{m}, steerTool{m}, answerTool{m}, stopTool{m}}
	return m
}

// Tools are Agent, get_subagent_result, steer_subagent, answer_subagent_question, and stop_subagent.
func (m *Manager) Tools() []core.Tool { return m.tools }

// Warnings were found by New: definitions naming tools a subagent cannot
// have, unconfigured or unlisted models, or skills the session lacks.
func (m *Manager) Warnings() []string { return m.warnings }

// Running counts the children queued, running, or waiting.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.active
	for _, c := range m.children {
		if c.delegates != nil {
			n += c.delegates.Running()
		}
	}
	return n
}

// Usage is the session's: the parent log's total, which holds every child
// run that ended, and the runs still live. Read under the lock that records
// a run's end, so no run is counted twice or missed.
func (m *Manager) Usage() core.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.o.ParentLog.Usage()
	for _, c := range m.children {
		if c.log != nil {
			u.Add(c.runUsage())
		}
	}
	return u
}

// ParentIdle declines every question that was delivered to the parent and
// is still unanswered. Called after a parent run that ended without error.
func (m *Manager) ParentIdle() {
	m.mu.Lock()
	declined := false
	for id, q := range m.questions {
		if q.state == questionDelivered {
			m.settleLocked(id, q, reply{text: declineText, isError: true})
			declined = true
		}
	}
	m.mu.Unlock()
	if declined {
		m.signal()
	}
}

// closeLimit bounds Close's wait, as the parent run's at exit is bounded.
const closeLimit = 5 * time.Second

// Close stops every child and waits for them, at most closeLimit, since a
// tool may ignore its cancellation; safe to call twice.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	t := time.NewTimer(closeLimit)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
		m.notice(fmt.Sprintf("Subagents did not stop within %s.", closeLimit))
	}
}

// Wakes receives after a child ended, asked, or had a question declined;
// wakes that arrive while nobody receives collapse into one.
func (m *Manager) Wakes() <-chan struct{} { return m.wake }

// signal sends on Wakes and wakes the session after a child ended, asked, or was declined.
func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
	if m.o.Wake != nil {
		m.o.Wake()
	}
}

func (m *Manager) wakeUI() {
	if m.o.Wake != nil {
		m.o.Wake()
	}
}

func (m *Manager) notice(text string) {
	if m.o.Sink != nil {
		m.o.Sink.Emit(core.Event{Kind: core.EvNotice, Text: text})
	}
}

// Enabled returns the enabled definitions in load order.
func (m *Manager) Enabled() []Definition {
	var out []Definition
	for _, d := range m.o.Definitions {
		if d.Enabled {
			out = append(out, d)
		}
	}
	return out
}

// lookup finds a definition by name, an exact match first, then ignoring case.
func (m *Manager) lookup(name string, enabledOnly bool) (Definition, bool) {
	var folded *Definition
	for i, d := range m.o.Definitions {
		if enabledOnly && !d.Enabled {
			continue
		}
		if d.Name == name {
			return d, true
		}
		if folded == nil && strings.EqualFold(d.Name, name) {
			folded = &m.o.Definitions[i]
		}
	}
	if folded != nil {
		return *folded, true
	}
	return Definition{}, false
}

func (m *Manager) enabledNames() []string {
	var names []string
	for _, d := range m.Enabled() {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	return names
}

// Mentions returns a note for each enabled subagent prompt mentions, once
// per subagent, asking the model to delegate to it.
func (m *Manager) Mentions(prompt string) []string {
	var notes []string
	seen := map[string]bool{}
	for _, word := range strings.Fields(prompt) {
		name, ok := strings.CutPrefix(word, agentdef.MentionPrefix)
		if !ok {
			continue
		}
		d, ok := m.lookup(strings.TrimRight(name, ".,;:!?)\"'"), true)
		if !ok || seen[d.Name] {
			continue
		}
		seen[d.Name] = true
		notes = append(notes, fmt.Sprintf("The user mentioned %s%s: they want that agent to handle this. Call the Agent tool with subagent_type %q and pass it the context it needs.", agentdef.MentionPrefix, d.Name, d.Name))
	}
	return notes
}

// selectTools returns the tools def gives a child, before ask_parent and
// context_recall are added, sorted by name.
func (m *Manager) selectTools(def Definition) []core.Tool {
	names := def.Tools
	if names == nil {
		names = defaultTools
	}
	var out []core.Tool
	if len(names) == 1 && names[0] == "*" {
		for _, t := range m.childTools {
			if !tools.ExplicitOnly(t) {
				out = append(out, t)
			}
		}
	} else {
		for _, n := range names {
			if t, ok := m.childTools[n]; ok {
				out = append(out, t)
			}
		}
	}
	// multi_grep exists only with fsearch and goes wherever grep or find does.
	has := func(name string) bool {
		return slices.ContainsFunc(out, func(t core.Tool) bool { return t.Spec().Name == name })
	}
	if mg, ok := m.childTools["multi_grep"]; ok && (has("grep") || has("find")) && !has("multi_grep") {
		out = append(out, mg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Spec().Name < out[j].Spec().Name })
	return out
}

// toolsSummary is the "(Tools: …)" part of the Agent description.
func (m *Manager) toolsSummary(def Definition) string {
	switch {
	case def.Tools == nil:
		return strings.Join(defaultTools, ", ")
	case len(def.Tools) == 1 && def.Tools[0] == "*":
		return "*"
	}
	var names []string
	for _, n := range def.Tools {
		if _, ok := m.childTools[n]; ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// slots is a FIFO queue of MaxRunning places. A waiter blocks on its own
// channel, which a release closes; nothing polls.
type slots struct {
	mu      sync.Mutex
	free    int
	waiters []chan struct{}
}

func newSlots(n int) *slots { return &slots{free: n} }

// tryAcquire takes a slot only when one is free and nobody waits for one.
func (s *slots) tryAcquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.free > 0 && len(s.waiters) == 0 {
		s.free--
		return true
	}
	return false
}

func (s *slots) acquire(ctx context.Context) error {
	s.mu.Lock()
	if s.free > 0 && len(s.waiters) == 0 {
		s.free--
		s.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	s.waiters = append(s.waiters, ch)
	s.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		for i, w := range s.waiters {
			if w == ch {
				s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
				s.mu.Unlock()
				return ctx.Err()
			}
		}
		s.mu.Unlock()
		// Granted while being cancelled: pass the slot on.
		s.release()
		return ctx.Err()
	}
}

func (s *slots) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiters) > 0 {
		close(s.waiters[0])
		s.waiters = s.waiters[1:]
		return
	}
	s.free++
}

// Package compact keeps a conversation within the model's window by
// collapsing old tool results and compacting older messages.
package compact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/hooks"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/session"
)

// Options configures conversation compaction and context accounting.
type Options struct {
	Log      *session.Log
	Settings config.ContextSettings // WithDefaults applied by New
	Window   func() int             // the current model's context window
	System   func() string
	// SystemParts is System split by source, for /context; nil or empty
	// when System does not come from prompt.Parts.
	SystemParts func() []prompt.Part
	Specs       func() []core.ToolSpec
	// SpecsChange: Specs may return other tools on any call, as a host
	// session's set_tools does, so they are estimated on every call
	// instead of once.
	SpecsChange bool
	Hooks       *hooks.Runner // nil: no PreCompact or SessionStart (subagents)
	Sink        core.Sink
	Carry       func(kept []string) (context, paths []string)
}

// Category reports estimated token use for one part of the context.
type Category struct {
	Name   string
	Tokens int
	Note   string     // for example "3 collapsed"
	Parts  []Category // what the category is made of, largest first
}

// Manager tracks context usage and compacts conversation history.
type Manager struct {
	o Options

	mu sync.Mutex
	// specs is the estimate of the tool specs, computed on first use because
	// they do not exist while New runs, and again on each use when
	// SpecsChange. The system prompt can change between runs, so it is
	// counted on every call.
	specs    int
	specsSet bool
	// The character estimate of the messages, kept per prefix: messages
	// before n do not change until the next collapse or compaction (key).
	cacheKey string
	cacheN   int
	cacheSum int
	// failed is set when an automatic compaction failed while failedPrompt
	// was the last user prompt; it is not tried again before another prompt.
	failed       bool
	failedPrompt string
}

var _ agent.ContextManager = (*Manager)(nil)

// New constructs a compaction manager with default settings applied.
func New(o Options) *Manager {
	o.Settings = o.Settings.WithDefaults()
	return &Manager{o: o}
}

// nothingLeft is the error of a compaction whose cut keeps everything.
type nothingLeft struct{ tokens int }

func (e nothingLeft) Error() string {
	return fmt.Sprintf("nothing left to compact: the kept messages alone are about %d tokens", e.tokens)
}

// view is one consistent reading of the log.
type view struct {
	msgs          []core.Message
	since         int
	afterCollapse int
	start         int // the first message after the summary and its hook context
	key           string
	stable        bool // no collapse or compaction happened while reading
}

func (m *Manager) view() view {
	k1, start := m.state()
	v := view{msgs: m.o.Log.Messages(), since: m.o.Log.SinceCompaction(), afterCollapse: m.o.Log.SinceCollapse(), start: start}
	k2, _ := m.state()
	v.key, v.stable = k1, k1 == k2
	n := len(v.msgs)
	v.since, v.afterCollapse, v.start = min(v.since, n), min(v.afterCollapse, n), min(v.start, n)
	return v
}

// state names the latest compaction and collapse, and where the messages
// after the summary begin.
func (m *Manager) state() (key string, start int) {
	comp, hasComp := m.o.Log.LastCompaction()
	coll, _ := m.o.Log.LastCollapse()
	if hasComp {
		start = 1 + len(comp.HookContext) + len(comp.WorkdirContext)
	}
	return comp.ID + "/" + coll.ID, start
}

func (m *Manager) fixedTokens() int {
	var system string
	if m.o.System != nil {
		system = m.o.System()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.specsSet || m.o.SpecsChange {
		var specs []core.ToolSpec
		if m.o.Specs != nil {
			specs = m.o.Specs()
		}
		m.specs, m.specsSet = fixedTokens("", specs), true
	}
	return ceil4(utf8.RuneCountInString(system)) + m.specs
}

// messageTokens is sumMessages(v.msgs), extending the cached prefix sum
// instead of passing over every message again.
func (m *Manager) messageTokens(v view) int {
	m.mu.Lock()
	n, sum := 0, 0
	if v.stable && m.cacheKey == v.key && m.cacheN <= len(v.msgs) {
		n, sum = m.cacheN, m.cacheSum
	}
	m.mu.Unlock()
	sum += sumMessages(v.msgs[n:])
	if v.stable {
		m.mu.Lock()
		m.cacheKey, m.cacheN, m.cacheSum = v.key, len(v.msgs), sum
		m.mu.Unlock()
	}
	return sum
}

func (m *Manager) chars(v view) int { return m.fixedTokens() + m.messageTokens(v) }

func (m *Manager) usage(v view) int {
	if i, total, ok := lastUsage(v.msgs, max(v.since, v.afterCollapse)); ok {
		return total + sumMessages(v.msgs[i+1:])
	}
	return m.chars(v)
}

// Tokens is the usage estimate; safe from any goroutine. It passes over the
// messages after the last usage only.
func (m *Manager) Tokens() int { return m.usage(m.view()) }

func (m *Manager) notice(text string) {
	if m.o.Sink != nil {
		m.o.Sink.Emit(core.Event{Kind: core.EvNotice, Text: text})
	}
}

func (m *Manager) window(model agent.Model) int {
	if model.ContextWindow != 0 {
		return model.ContextWindow
	}
	return m.o.Window()
}

// Before compacts when the usage estimate exceeds the window minus the
// reserve; otherwise it collapses old tool results when the character
// estimate is above the threshold and collapsing is armed.
func (m *Manager) Before(ctx context.Context, model agent.Model) error {
	s := m.o.Settings
	window := m.window(model)
	v := m.view()
	if m.usage(v) > window-s.ReserveTokens && !m.held(v) {
		err := m.compact(ctx, model, "auto", "")
		var nothing nothingLeft
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case !errors.As(err, &nothing):
			m.mu.Lock()
			m.failed, m.failedPrompt = true, m.lastPrompt(v)
			m.mu.Unlock()
			m.notice("Compaction failed: " + err.Error())
			return nil
		}
	}
	if s.CollapsePercent >= 100 {
		return nil
	}
	if h, ok := model.Provider.(core.ConversationHolder); ok && h.HoldsConversation() {
		return nil
	}
	return m.collapse(window)
}

// held reports whether an automatic compaction failed and no user prompt
// has arrived since, so that every request of a run does not pay for
// another summary attempt.
func (m *Manager) held(v view) bool {
	m.mu.Lock()
	failed, prompt := m.failed, m.failedPrompt
	m.mu.Unlock()
	return failed && m.lastPrompt(v) == prompt
}

// lastPrompt is the entry id of the last message the user wrote: a prompt
// or a steering message, not an injected one.
func (m *Manager) lastPrompt(v view) string {
	for i := len(v.msgs) - 1; i >= v.start; i-- {
		if v.msgs[i].Role == core.RoleUser && !m.o.Log.Injected(i) {
			return m.o.Log.EntryID(i)
		}
	}
	return ""
}

func (m *Manager) collapse(window int) error {
	s := m.o.Settings
	v := m.view()
	before := m.chars(v)
	threshold := window * s.CollapsePercent / 100
	if before <= threshold {
		return nil
	}
	if last, ok := m.o.Log.LastCollapse(); ok && last.TokensAfter > threshold {
		return nil
	}
	var handles []string
	after := before
	for _, i := range SelectCollapse(v.msgs, m.o.Log.Collapsed, v.start, s.CollapseKeepTurns, s.CollapseMinBytes) {
		id := m.o.Log.EntryID(i)
		if id == "" {
			continue
		}
		stub := v.msgs[i]
		stub.Blocks = []core.Block{{Type: core.BlockText, Text: session.Stub(stub, id)}}
		after += EstimateMessage(stub) - EstimateMessage(v.msgs[i])
		handles = append(handles, id)
	}
	if len(handles) == 0 {
		return nil
	}
	if err := m.o.Log.Append(session.Entry{Kind: session.KindCollapse, Handles: handles, TokensBefore: before, TokensAfter: after}); err != nil {
		return err
	}
	m.notice(fmt.Sprintf("Collapsed %d old tool results (handles kept).", len(handles)))
	return nil
}

// Overflow compacts after the provider rejected a request as too large.
func (m *Manager) Overflow(ctx context.Context, model agent.Model) error {
	m.mu.Lock()
	m.failed = false
	m.mu.Unlock()
	return m.compact(ctx, model, "auto", "")
}

// Compact compacts now, for /compact.
func (m *Manager) Compact(ctx context.Context, model agent.Model, instructions string) error {
	return m.compact(ctx, model, "manual", instructions)
}

func (m *Manager) compact(ctx context.Context, model agent.Model, trigger, instructions string) error {
	v := m.view()
	cut := CutPoint(v.msgs, v.start, KeepRecent(m.o.Settings, m.window(model)))
	if cut <= v.start {
		return nothingLeft{tokens: m.messageTokens(v)}
	}
	firstKept := m.o.Log.EntryID(cut)
	if firstKept == "" {
		return errors.New("the message at the cut has no entry id")
	}
	tokensBefore := m.usage(v)
	prev, _ := m.o.Log.LastCompaction()
	dropped := v.msgs[v.start:cut]

	if m.o.Hooks != nil {
		m.o.Hooks.PreCompact(ctx, trigger, instructions)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	text, usage, err := m.summarize(ctx, model, dropped, prev.Summary, instructions)
	if err != nil {
		m.recordUsage(usage)
		return err
	}
	read, modified := FileLists(dropped, prev.ReadFiles, prev.ModifiedFiles)
	var hookContext []string
	if m.o.Hooks != nil {
		hookContext = m.o.Hooks.SessionStart(ctx, "compact", model.ID)
		if ctx.Err() != nil {
			m.recordUsage(usage)
			return ctx.Err()
		}
	}
	var workdirContext, workdirPaths []string
	if m.o.Carry != nil {
		var kept []string
		for i := cut; i < len(v.msgs); i++ {
			kept = append(kept, m.o.Log.InjectedPaths(i)...)
		}
		workdirContext, workdirPaths = m.o.Carry(kept)
	}
	summary := text + fileSections(read, modified)
	if todos := formatStoredTodos(m.o.Log); todos != "" {
		summary += "\n\n<current-tasks>\n" + todos + "\n</current-tasks>"
	}
	err = m.o.Log.Append(session.Entry{
		Kind:           session.KindCompaction,
		Summary:        summary,
		FirstKept:      firstKept,
		TokensBefore:   tokensBefore,
		ReadFiles:      read,
		ModifiedFiles:  modified,
		HookContext:    hookContext,
		WorkdirContext: workdirContext,
		WorkdirPaths:   workdirPaths,
		Usage:          usage,
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.failed = false
	m.mu.Unlock()
	m.notice(fmt.Sprintf("Compacted the conversation (%d → %d tokens).", tokensBefore, m.Tokens()))
	return nil
}

// handoffFocus turns the summary into a document a fresh session starts from.
const handoffFocus = "This summary is a handoff document: a new session continues the work from it alone, without this conversation. Make Key Decisions and Next Steps complete enough to continue without asking."

// Handoff writes a handoff document from the conversation as the next
// request would see it: the latest summary and the messages after it. The
// request's usage is recorded like a compaction's; the log is not changed
// otherwise. edited adds paths changed outside the view, by subagents.
func (m *Manager) Handoff(ctx context.Context, model agent.Model, instructions string, edited []string) (string, error) {
	v := m.view()
	prev, _ := m.o.Log.LastCompaction()
	msgs := v.msgs[v.start:]
	if len(msgs) == 0 && prev.Summary == "" {
		return "", errors.New("nothing to hand off: the conversation is empty")
	}
	focus := handoffFocus
	if instructions != "" {
		focus += " " + instructions
	}
	text, usage, err := m.summarize(ctx, model, msgs, prev.Summary, focus)
	if usage != nil {
		_ = m.o.Log.Append(session.Entry{Kind: session.KindUsage, Source: "handoff", Usage: usage})
	}
	if err != nil {
		return "", err
	}
	_, modified := FileLists(msgs, prev.ReadFiles, append(slices.Clone(prev.ModifiedFiles), edited...))
	list := "- none"
	if len(modified) > 0 {
		list = "- " + strings.Join(modified, "\n- ")
	}
	text += "\n\n## Files Changed\n" + list + "\n\nChanges made through bash are not listed."
	return text, nil
}

// recordUsage keeps the usage of a summary request that wrote no
// compaction entry, so the session's totals include what it cost.
func (m *Manager) recordUsage(u *core.Usage) {
	if u != nil {
		_ = m.o.Log.Append(session.Entry{Kind: session.KindUsage, Source: "compaction", Usage: u})
	}
}

// summarize sends the summary request with the session's model and the
// agent's retry rule, and forwards only retry notices to the sink. The
// usage is the reply's, also when the summary failed.
func (m *Manager) summarize(ctx context.Context, model agent.Model, msgs []core.Message, previous, instructions string) (string, *core.Usage, error) {
	maxChars := 0
	if w := m.window(model); w > 0 {
		budgetTokens := max(4000, w-m.o.Settings.ReserveTokens-4000)
		maxChars = budgetTokens * 3
	}
	req := core.Request{
		Model:     model.ID,
		System:    SystemPrompt,
		Messages:  []core.Message{{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: summaryPrompt(msgs, previous, instructions, maxChars)}}}},
		Thinking:  model.Thinking,
		SessionID: m.o.Log.ID(),
	}
	reply, err := agent.Stream(ctx, model.Provider, req, func(e core.Event) {
		if (e.Kind == core.EvRetry || e.Kind == core.EvNotice) && m.o.Sink != nil {
			m.o.Sink.Emit(e)
		}
	})
	if ctx.Err() != nil {
		return "", reply.Usage, ctx.Err()
	}
	if err != nil {
		return "", reply.Usage, err
	}
	text, err := summaryText(reply)
	return text, reply.Usage, err
}

// Breakdown is what occupies the context, by category, for /context; safe
// from any goroutine.
func (m *Manager) Breakdown() []Category {
	var system string
	var specs []core.ToolSpec
	if m.o.System != nil {
		system = m.o.System()
	}
	if m.o.Specs != nil {
		specs = m.o.Specs()
	}
	v := m.view()
	_, hasSummary := m.o.Log.LastCompaction()
	cats := []Category{
		{Name: "System prompt", Tokens: fixedTokens(system, nil), Parts: m.systemParts()},
		{Name: "Tools", Tokens: fixedTokens("", specs), Parts: specParts(specs)},
		{Name: "Summary"},
		{Name: "User messages"},
		{Name: "Assistant messages"},
		{Name: "Tool results"},
		{Name: "Injected messages"},
	}
	collapsed := 0
	for i, msg := range v.msgs {
		t := EstimateMessage(msg)
		switch {
		case i == 0 && hasSummary:
			cats[2].Tokens += t
		case msg.Role == core.RoleTool:
			cats[5].Tokens += t
			if m.o.Log.Collapsed(i) {
				collapsed++
			}
		case msg.Role == core.RoleAssistant:
			cats[4].Tokens += t
		case m.o.Log.Injected(i):
			cats[6].Tokens += t
		default:
			cats[3].Tokens += t
		}
	}
	if collapsed > 0 {
		cats[5].Note = fmt.Sprintf("%d collapsed", collapsed)
	}
	return append(cats, Category{Name: "Free space", Tokens: max(0, m.o.Window()-m.usage(v))})
}

func (m *Manager) systemParts() []Category {
	if m.o.SystemParts == nil {
		return nil
	}
	var cats []Category
	for _, p := range m.o.SystemParts() {
		cats = append(cats, Category{Name: p.Name, Tokens: ceil4(utf8.RuneCountInString(p.Text))})
	}
	return bySize(cats)
}

func specParts(specs []core.ToolSpec) []Category {
	var cats []Category
	for _, s := range specs {
		if data, err := json.Marshal(s); err == nil {
			cats = append(cats, Category{Name: s.Name, Tokens: ceil4(len(data))})
		}
	}
	return bySize(cats)
}

func bySize(cats []Category) []Category {
	slices.SortStableFunc(cats, func(a, b Category) int { return b.Tokens - a.Tokens })
	return cats
}

// LastUsage is the usage the provider reported for the last request in the
// context, if any; safe from any goroutine.
func (m *Manager) LastUsage() (core.Usage, bool) {
	v := m.view()
	i, _, ok := lastUsage(v.msgs, max(v.since, v.afterCollapse))
	if !ok {
		return core.Usage{}, false
	}
	return *v.msgs[i].Usage, true
}

// Tools is context_recall and todo_write, bound to the log.
func (m *Manager) Tools() []core.Tool {
	return []core.Tool{recallTool{log: m.o.Log}, todoTool{log: m.o.Log}}
}

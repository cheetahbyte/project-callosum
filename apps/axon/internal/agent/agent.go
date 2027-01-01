// Package agent runs model conversations and dispatches their tool calls.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/trace"
)

const (
	maxRetries       = 3
	defaultRetryBase = 2 * time.Second
	maxRetryDelay    = 60 * time.Second
	maxStopContinues = 8
)

var (
	// ErrTurnLimit is returned when a run exceeds its turn limit.
	ErrTurnLimit = errors.New("turn limit exceeded")
	// ErrOverflowRecovery is returned when compact-and-retry after a context
	// overflow still fails.
	ErrOverflowRecovery = errors.New("context overflow recovery failed after one compact-and-retry attempt. Try reducing context or switching to a larger-context model")
)

// Model is the provider and model a request is sent to.
type Model struct {
	Provider      core.Provider
	ProviderName  string
	ID            string
	Thinking      string
	ContextWindow int // zero leaves the window to the context manager
}

// ContextManager keeps the conversation within the model's window.
type ContextManager interface {
	// Before runs before every model request, before queued messages are
	// delivered. It may append collapse or compaction entries to the log. An
	// error other than the context's ends the run.
	Before(ctx context.Context, m Model) error
	// Overflow runs when the provider rejected a request as too large, at most
	// once per Run or Continue; nil retries the request, an error fails the run.
	Overflow(ctx context.Context, m Model) error
}

// ToolDecision is what a hook decides about one tool call.
type ToolDecision struct {
	Block   string          // PreToolUse: not run, the model gets Block as an error result; PostToolUse: added as feedback
	Args    json.RawMessage // PreToolUse: replaces the arguments, validated again
	Context []string        // added to the result as one <system-reminder> block
	Stop    string          // the run ends after this reply's calls, with a notice
}

// Hooks are called at the agent's hook points. PostToolUse is called only
// for calls that ran and finished while the run's context was live.
type Hooks interface {
	UserPromptSubmit(ctx context.Context, prompt string) (block string, context []string)
	PreToolUse(ctx context.Context, call core.Block, args json.RawMessage) ToolDecision
	PostToolUse(ctx context.Context, call core.Block, args json.RawMessage, result core.ToolResult) ToolDecision
	Stop(ctx context.Context, lastText string, active bool) (reason string)
}

// ErrPromptBlocked is returned when a hook blocks a prompt.
var ErrPromptBlocked = errors.New("prompt blocked by hook")

// ErrRunActive is returned when a run or pending check already holds the agent.
var ErrRunActive = errors.New("a run is already in progress")

// Gate decides whether the work of a run is finished. Begin is called when a
// Run or Continue starts, in the working directory; Finish where the run
// would end after the Stop hooks, with the paths Edited reports. A non-empty
// result is injected with source "check" and the run continues. Note is
// called with Edited when every Run or Continue returns, however it ended.
// Begin may take the baseline concurrently; the wait it returns is called
// before the run's first tool call.
type Gate interface {
	Begin(ctx context.Context, dir string) (wait func())
	Note(edited []string)
	Finish(ctx context.Context, env core.ToolEnv, edited []string) check.Inject
	Pending() bool
}

// Options configures an Agent and its dependencies.
type Options struct {
	Provider     core.Provider
	ProviderName string
	Model        string
	Thinking     string
	System       func() string
	Tools        []core.Tool
	Log          *session.Log
	Env          core.ToolEnv
	Workdir      core.Workdir
	Sink         core.Sink
	Hooks        Hooks          // nil runs none
	Context      ContextManager // nil: none
	Gate         Gate           // nil: none
	MaxTurns     int            // replies per Run or Continue; 0 is unlimited
	// Resolve returns a tool for a name the agent does not hold. Only nested
	// calls consult it; the model is never offered what it returns. nil: none.
	Resolve func(name string) (core.Tool, bool)
	// Snapshot, when set, replaces Tools: it is read before every model
	// request, which offers its tools, and the request's calls, nested ones
	// included, run against that same set.
	Snapshot func() []core.Tool
	// Mentions returns notes injected after a prompt about the subagents it
	// mentions. nil: none.
	Mentions func(prompt string) []string
	// ReadOnly is the initial mode. The mode message is set pending when it
	// differs from what the log's mode entries and mode messages told the model.
	ReadOnly bool
	// Fence is the initial file-scope fence; a prompt of Run that names a
	// plan task replaces it. nil: none.
	Fence *check.Fence
	// NoFence never derives a fence from a prompt (host mode).
	NoFence bool
	// Streak is the run of read-only calls whose multiples get a reminder; 0 is off.
	Streak int

	ContextWindow int

	// Exporter delivers trace spans on run end; nil falls back to trace.DefaultExporter().
	Exporter trace.Exporter
	// TraceAttrs are attached to each run's root span (e.g. subagent metadata).
	TraceAttrs []trace.Attr
}

// queued is a user message (source empty), with msg.FollowUp held until the
// run would end, or an injected message whose text is msg.Text.
type queued struct {
	source    string
	msg       core.QueuedMessage
	paths     []string
	delivered func()
	expired   func() bool
}

// Agent manages a model conversation and executes its tools.
type Agent struct {
	o     Options
	tools map[string]core.Tool

	mu     sync.Mutex
	queue  []queued
	used   map[string]core.Provider
	edited []string          // by successful edit and write calls of the current run
	lines  map[string][2]int // added and removed lines per edited path
	active bool              // held by Run, Continue, or FinishPending; see acquire
	// gateWaits is set when the last run's gate left the work pending because
	// subagents were running; FinishPending fires only then.
	gateWaits bool
	readOnly  bool
	// modeKnown is the mode the model was last told; modePending is set while
	// readOnly differs from it and the mode message waits for the next request.
	modeKnown    bool
	modePending  bool
	modeMu       sync.Mutex    // held while the mode changes or its entry or message is appended
	bashSlot     chan struct{} // held by a bash call that runs in read-only mode
	fence        *check.Fence
	fenced       map[string]bool // paths reminded about under fence
	streak       int             // read-only calls in a row in the current run
	errStreak    int             // consecutive failing tool calls in the current run
	lastErrSig   string
	sameErrCount int
	// gateWait is what the gate's Begin returned for the run that holds the
	// agent; only that run's goroutine touches it.
	gateWait func()
	rec      *trace.Recorder // active run's trace recorder, guarded by mu

	snap atomic.Pointer[toolSnapshot] // the last request's tools under Options.Snapshot

	nestedMu sync.Mutex
	nested   map[string]*nestedState // by id of the running parent call
	fileMu   sync.Mutex
	files    map[string]*fileLock // by written path
}

// New constructs an Agent with the given options.
func New(o Options) *Agent {
	a := &Agent{o: o, tools: map[string]core.Tool{}, nested: map[string]*nestedState{}, files: map[string]*fileLock{}, bashSlot: make(chan struct{}, 1)}
	a.o.Env.Nested = a
	if o.Log != nil {
		logged, pending := o.Log.Mode()
		a.modeKnown = logged != pending
	}
	a.readOnly = o.ReadOnly
	a.fence = o.Fence
	a.modePending = a.readOnly != a.modeKnown
	for _, t := range o.Tools {
		a.tools[t.Spec().Name] = t
	}
	if o.System == nil {
		a.o.System = func() string { return "" }
	}
	return a
}

var retryBase = sync.OnceValue(func() time.Duration {
	if ms, err := strconv.Atoi(os.Getenv("AXON_RETRY_BASE_MS")); err == nil && ms >= 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return defaultRetryBase
})

// RetryBase is AXON_RETRY_BASE_MS, or 2 seconds.
func RetryBase() time.Duration { return retryBase() }

// Steer queues text that is delivered as a user message before the next model request.
func (a *Agent) Steer(text string) { a.Enqueue(core.QueuedMessage{Text: text}) }

// FollowUp queues text that is delivered as a user message once the run would
// otherwise end, one message per run end, in the order queued.
func (a *Agent) FollowUp(text string) { a.Enqueue(core.QueuedMessage{Text: text, FollowUp: true}) }

// Enqueue queues m as steering or, with m.FollowUp, as a follow-up. Its
// display part is only handed back, in the delivery event and the snapshot.
func (a *Agent) Enqueue(m core.QueuedMessage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.queue = append(a.queue, queued{msg: m})
}

// Inject queues text from source with the steering messages. It is recorded
// as an injected entry when delivered.
func (a *Agent) Inject(source, text string) { a.InjectNotify(source, text, nil) }

// InjectFiles queues a steering message with the associated file paths.
func (a *Agent) InjectFiles(source, text string, paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.queue = append(a.queue, queued{source: source, msg: core.QueuedMessage{Text: text}, paths: append([]string(nil), paths...)})
}

// InjectNotify is Inject, and calls delivered (when not nil) right after the
// message has been appended to the log, from the run's goroutine.
func (a *Agent) InjectNotify(source, text string, delivered func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.queue = append(a.queue, queued{source: source, msg: core.QueuedMessage{Text: text}, delivered: delivered})
}

func (a *Agent) injectGate(in check.Inject) {
	if in.Text == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.queue = append(a.queue, queued{source: "check", msg: core.QueuedMessage{Text: in.Text}, delivered: in.Delivered, expired: in.Expired})
}

// PendingCounts returns how many steering and follow-up messages have not
// been delivered yet.
func (a *Agent) PendingCounts() (steering, followUps int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, q := range a.queue {
		switch {
		case q.msg.FollowUp:
			followUps++
		case q.source == "":
			steering++
		}
	}
	return steering, followUps
}

// Queued counts the steering and injected messages not yet delivered.
// Follow-ups are not counted: they wait for the run's end. Nor are client
// entries: they join the next request but never call for one.
func (a *Agent) Queued() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, q := range a.queue {
		if !q.msg.FollowUp && q.msg.Client == nil && (q.expired == nil || !q.expired()) {
			n++
		}
	}
	return n
}

// QueuedFrom counts the injected messages not yet delivered whose source is
// one of sources.
func (a *Agent) QueuedFrom(sources ...string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, q := range a.queue {
		for _, s := range sources {
			if q.source != "" && q.source == s {
				n++
				break
			}
		}
	}
	return n
}

// GateWaits reports whether the last run's gate left the work pending
// because subagents were running, which FinishPending needs to act.
func (a *Agent) GateWaits() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.gateWaits
}

// SetModel applies from the next request. The model_change entry is written
// before that request, so a change that is never used leaves no file behind.
func (a *Agent) SetModel(p core.Provider, providerName, model, thinking string) {
	a.SetModelSnapshot(Model{Provider: p, ProviderName: providerName, ID: model, Thinking: thinking})
}

// SetModelSnapshot updates the request settings and their context window together.
func (a *Agent) SetModelSnapshot(m Model) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.o.Provider, a.o.ProviderName, a.o.Model, a.o.Thinking = m.Provider, m.ProviderName, m.ID, m.Thinking
	a.o.ContextWindow = m.ContextWindow
}

// SetReadOnly switches read-only mode from the next tool call. It sets the
// mode message pending, or clears it when the model already knows the mode,
// and records the mode entry once the session file exists.
func (a *Agent) SetReadOnly(on bool) {
	a.modeMu.Lock()
	defer a.modeMu.Unlock()
	a.mu.Lock()
	a.readOnly = on
	a.modePending = on != a.modeKnown
	a.mu.Unlock()
	if !a.o.Log.Saved() {
		return
	}
	if err := a.recordMode(); err != nil {
		a.emit(core.Event{Kind: core.EvNotice, Text: "Could not record the mode in the session: " + err.Error()})
	}
}

// Fence returns the current file-scope fence. Callers must not mutate it.
func (a *Agent) Fence() *check.Fence {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.fence
}

// SetFence replaces the file-scope fence, nil for none, and forgets which
// paths were reminded about.
func (a *Agent) SetFence(f *check.Fence) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.fence, a.fenced = f, nil
}

// fenceFrom sets the fence when prompt names one plan task with a Files line.
func (a *Agent) fenceFrom(prompt string) {
	if a.o.NoFence {
		return
	}
	plan, task, ok := check.PromptReference(prompt, a.dir())
	if !ok {
		return
	}
	if f, ok := check.LoadFence(plan, task); ok {
		a.SetFence(f)
	}
}

// ReadOnly reports whether read-only mode is on.
func (a *Agent) ReadOnly() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.readOnly
}

// recordMode appends a mode entry when the log's mode differs from the
// agent's. The caller holds modeMu.
func (a *Agent) recordMode() error {
	on := a.ReadOnly()
	if logged, _ := a.o.Log.Mode(); logged == on {
		return nil
	}
	text := session.ModeNormal
	if on {
		text = session.ModeReadOnly
	}
	return a.o.Log.Append(session.Entry{Kind: session.KindMode, Text: text})
}

const (
	modeOnText  = "The user turned on read-only mode. edit and write calls are refused, and commands must not change files: investigate, review, or answer without changing anything. If a change is needed, ask the user to turn the mode off with /ro."
	modeOffText = "The user turned off read-only mode. Editing files is allowed again."
)

// deliverMode records the mode entry and then, when pending, the mode
// message, before anything queued. modeMu is held throughout, so the mode
// cannot change between the entry and the message that describes it.
func (a *Agent) deliverMode() error {
	a.modeMu.Lock()
	defer a.modeMu.Unlock()
	if err := a.recordMode(); err != nil {
		return err
	}
	a.mu.Lock()
	pending, on := a.modePending, a.readOnly
	a.mu.Unlock()
	if !pending {
		return nil
	}
	text, mode := modeOffText, session.ModeNormal
	if on {
		text, mode = modeOnText, session.ModeReadOnly
	}
	if err := a.o.Log.Append(session.Entry{Kind: session.KindInjected, Source: "mode", Text: text, Mode: mode}); err != nil {
		return err
	}
	a.mu.Lock()
	a.modePending, a.modeKnown = false, on
	a.mu.Unlock()
	return nil
}

// Usage is the session's total from its log: every reply, summary request,
// and ended subagent run, including those of earlier processes.
func (a *Agent) Usage() core.Usage { return a.o.Log.Usage() }

func (a *Agent) emit(e core.Event) {
	if a.o.Sink != nil {
		a.o.Sink.Emit(e)
	}
}

// Model returns the model the next request uses.
func (a *Agent) Model() Model {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Model{Provider: a.o.Provider, ProviderName: a.o.ProviderName, ID: a.o.Model, Thinking: a.o.Thinking, ContextWindow: a.o.ContextWindow}
}

// TakeQueued removes and returns the queued user messages, for a caller that
// finds messages left over after Run returned, in QueuedSnapshot's order.
// Injected ones stay queued.
func (a *Agent) TakeQueued() []core.QueuedMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.userMessages()
	rest := a.queue[:0]
	for _, q := range a.queue {
		if q.source != "" {
			rest = append(rest, q)
		}
	}
	a.queue = rest
	return out
}

// QueuedSnapshot returns the user messages not yet delivered: steering
// first, then follow-ups, each in the order queued.
func (a *Agent) QueuedSnapshot() []core.QueuedMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.userMessages()
}

// userMessages is QueuedSnapshot for a caller that holds mu.
func (a *Agent) userMessages() []core.QueuedMessage {
	var steering, followUps []core.QueuedMessage
	for _, q := range a.queue {
		switch {
		case q.source != "":
		case q.msg.FollowUp:
			followUps = append(followUps, q.msg)
		default:
			steering = append(steering, q.msg)
		}
	}
	return append(steering, followUps...)
}

// promoteFollowUp makes the oldest follow-up deliverable and reports whether
// there was one.
func (a *Agent) promoteFollowUp() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.queue {
		if a.queue[i].msg.FollowUp {
			a.queue[i].msg.FollowUp = false
			a.queue[i].msg.PromotedFollowUp = true
			return true
		}
	}
	return false
}

// deliver appends what is queued to the log, in arrival order: everything
// but follow-ups, or with injectedOnly only the injected messages, leaving
// steering queued. Without injectedOnly the pending mode message comes first.
// On cancellation or append failure, the uncommitted suffix stays queued.
func (a *Agent) deliver(ctx context.Context, injectedOnly bool) error { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	// The mode message follows a prompt, so a child's first user message
	// stays its prompt.
	if !injectedOnly {
		if err := a.deliverMode(); err != nil {
			return err
		}
	}
	a.mu.Lock()
	var items, rest []queued
	for _, q := range a.queue {
		if q.msg.FollowUp || injectedOnly && q.source == "" {
			rest = append(rest, q)
		} else {
			items = append(items, q)
		}
	}
	a.queue = rest
	a.mu.Unlock()
	for i, q := range items {
		if q.expired != nil && q.expired() {
			continue
		}
		var off int64
		var id string
		err := ctx.Err()
		if err == nil {
			if q.source == "" {
				id, off, err = a.appendInput(steeringMessage(q.msg), &q.msg, trace.Context{})
			} else {
				err = a.o.Log.Append(session.Entry{Kind: session.KindInjected, Source: q.source, Text: q.msg.Text, Paths: q.paths})
			}
		}
		if err != nil {
			a.mu.Lock()
			a.queue = append(items[i:len(items):len(items)], a.queue...)
			a.mu.Unlock()
			return err
		}
		if q.source == "" {
			a.emit(core.Event{Kind: core.EvDelivered, Queued: &q.msg, Offset: off, EntryID: id})
		}
		if q.delivered != nil {
			q.delivered()
		}
	}
	return nil
}

func (a *Agent) appendMessage(m core.Message) error {
	_, err := a.appendMessageAt(m)
	return err
}

// appendMessageAt is appendMessage that returns the entry's byte offset.
func (a *Agent) appendMessageAt(m core.Message) (int64, error) {
	return a.o.Log.AppendAt(session.Entry{Kind: session.KindMessage, Message: &m})
}

// core cannot name *session.Submission, so core.Reservation is its Cancel half.
var _ core.Reservation = (*session.Submission)(nil)

// AppendNow commits client entry q through its Reservation at once, without
// a run. It holds the run while it writes, so q cannot land between a tool
// call and its result, and returns ErrRunActive while a run is active.
func (a *Agent) AppendNow(q core.QueuedMessage) (string, int64, error) {
	if q.Client == nil || q.Reservation == nil {
		if q.Reservation != nil {
			q.Reservation.Cancel()
		}
		return "", 0, errors.New("AppendNow requires a reserved client entry")
	}
	if !a.acquire() {
		q.Reservation.Cancel()
		return "", 0, ErrRunActive
	}
	defer a.release()
	return a.appendInput(steeringMessage(q), &q, trace.Context{})
}

// appendInput appends user input m, or commits it through q's Reservation
// with q's metadata, as a client entry when q.Client is set. Only a committed
// input returns an entry ID; a failed Commit still consumes the reservation.
func (a *Agent) appendInput(m core.Message, q *core.QueuedMessage, tc trace.Context) (string, int64, error) {
	e := session.Entry{Kind: session.KindMessage, Message: &m, TraceID: tc.TraceID, SpanID: tc.SpanID}
	var r core.Reservation
	if q != nil {
		r, e.Metadata = q.Reservation, q.Metadata
		if q.Client != nil {
			e.Kind, e.ClientKind, e.Data = session.KindClient, q.Client.Kind, q.Client.Data
			if len(m.Blocks) == 0 {
				e.Message = nil
			}
		}
	}
	if r == nil {
		off, err := a.o.Log.AppendAt(e)
		return "", off, err
	}
	sub, ok := r.(*session.Submission)
	if !ok {
		r.Cancel()
		return "", 0, errors.New("reservation cannot commit")
	}
	return sub.Commit(e)
}

func (a *Agent) appendTracedMessageAt(m core.Message, tc trace.Context, parentSpanID string, elapsedMS int64) (int64, error) {
	return a.o.Log.AppendAt(session.Entry{
		Kind:         session.KindMessage,
		Message:      &m,
		TraceID:      tc.TraceID,
		SpanID:       tc.SpanID,
		ParentSpanID: parentSpanID,
		ElapsedMS:    elapsedMS,
	})
}

func (a *Agent) recorder() *trace.Recorder {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.rec
}

func (a *Agent) startRunTrace(ctx context.Context) (context.Context, func(error)) {
	exp := a.o.Exporter
	if exp == nil {
		exp = trace.DefaultExporter()
	}
	rec := trace.NewRecorder(ctx, exp)
	a.mu.Lock()
	a.rec = rec
	a.mu.Unlock()

	m := a.Model()
	attrs := make([]trace.Attr, 0, 4+len(a.o.TraceAttrs))
	if dir := a.dir(); dir != "" {
		attrs = append(attrs, trace.String(trace.AttrAxonCwd, dir))
	}
	if a.o.Log != nil {
		attrs = append(attrs, trace.String(trace.AttrAxonSessionID, a.o.Log.ID()))
	}
	if m.ProviderName != "" {
		attrs = append(attrs, trace.String(trace.AttrGenAIProvider, m.ProviderName))
	}
	if m.ID != "" {
		attrs = append(attrs, trace.String(trace.AttrGenAIRequestModel, m.ID))
	}
	attrs = append(attrs, a.o.TraceAttrs...)
	runCtx, root := rec.Start(ctx, "axon.run", trace.KindInternal, attrs...)
	return runCtx, func(err error) {
		rec.End(root, err, trace.String(trace.AttrAxonRunOutcome, runOutcome(err)))
		rec.Flush()
		a.mu.Lock()
		if a.rec == rec {
			a.rec = nil
		}
		a.mu.Unlock()
	}
}

// runOutcome classifies a run's error for telemetry: a cancelled context is
// the user interrupting.
func runOutcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "interrupted"
	default:
		return "failed"
	}
}

// recordModel appends a model_change entry when the log's last one differs
// from the model about to be used.
func (a *Agent) recordModel(m Model) error {
	p, id, thinking, ok := a.o.Log.Model()
	if ok && p == m.ProviderName && id == m.ID && thinking == m.Thinking {
		return nil
	}
	return a.o.Log.Append(session.Entry{Kind: session.KindModelChange, Provider: m.ProviderName, Model: m.ID, Thinking: m.Thinking})
}

func (a *Agent) dir() string {
	if a.o.Workdir != nil {
		return a.o.Workdir.Dir()
	}
	return a.o.Env.Cwd
}

func userMessage(text string) core.Message {
	return core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}
}

func steeringMessage(q core.QueuedMessage) core.Message {
	m := userMessage(q.Text)
	if q.Text == "" {
		m.Blocks = nil
	}
	m.Blocks = append(m.Blocks, q.Images...)
	return m
}

// Run appends user and talks to the model until it stops calling tools and
// nothing is queued. On cancellation the session keeps the partial reply and
// a result for every tool call, and the context's error is returned. A
// prompt blocked by a UserPromptSubmit hook appends nothing.
func (a *Agent) Run(ctx context.Context, user core.Message) error {
	return a.run(ctx, user, nil)
}

// RunQueued runs a late queued input as a fresh prompt, including prompt hooks.
// It emits EvDelivered only after the input is appended to the session log.
// With input.Reservation it commits instead, and cancels the reservation on
// any return before delivery.
func (a *Agent) RunQueued(ctx context.Context, input core.QueuedMessage) error {
	return a.run(ctx, steeringMessage(input), &input)
}

func (a *Agent) run(ctx context.Context, user core.Message, input *core.QueuedMessage) (err error) {
	var reservation core.Reservation
	if input != nil && input.Reservation != nil {
		reservation = input.Reservation
		defer reservation.Cancel()
	}
	if !a.acquire() {
		return ErrRunActive
	}
	defer a.release()
	ctx, finishTrace := a.startRunTrace(ctx)
	defer func() { finishTrace(err) }()
	a.emit(core.Event{Kind: core.EvRunStart})
	defer func() { a.emit(core.Event{Kind: core.EvRunEnd, Err: err}) }()
	defer a.endRun()
	defer func() { err = a.noteStop(ctx, err) }()

	var extra []string
	if a.o.Hooks != nil {
		block, added := a.o.Hooks.UserPromptSubmit(core.WithCwd(ctx, a.dir()), user.Text())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if block != "" {
			return fmt.Errorf("%w: %s", ErrPromptBlocked, block)
		}
		extra = added
	}
	if err := a.recordModel(a.Model()); err != nil {
		return err
	}
	// What was injected before the prompt, such as SessionStart context,
	// precedes it; steering messages keep their place after it.
	if err := a.deliver(ctx, true); err != nil {
		return err
	}
	if input != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	tc, _ := trace.FromContext(ctx)
	id, off, err := a.appendInput(user, input, tc)
	if err != nil {
		return err
	}
	if input != nil {
		a.emit(core.Event{Kind: core.EvDelivered, Queued: input, Offset: off, EntryID: id})
	}
	a.fenceFrom(user.Text())
	for _, text := range extra {
		a.Inject("hook:UserPromptSubmit", text)
	}
	if a.o.Mentions != nil {
		for _, text := range a.o.Mentions(user.Text()) {
			a.Inject("mention", text)
		}
	}
	a.beginGate(ctx)
	defer a.noteGate()
	return a.loop(ctx)
}

// Continue runs the loop without a new user message, to deliver what is
// queued. It returns nil at once when nothing is.
func (a *Agent) Continue(ctx context.Context) error {
	if !a.acquire() {
		return ErrRunActive
	}
	defer a.release()
	return a.continueOwned(ctx)
}

// ContinueInterrupted completes a reply the log reports as Interrupted, from
// the durable context. It adds no user message. A call without a saved
// result runs again only when it was saved replay-safe, its tool is still
// replay-safe, and it has attempts left; every other one gets an unknown
// outcome. It returns nil at once when nothing is interrupted or queued.
func (a *Agent) ContinueInterrupted(ctx context.Context) error {
	if !a.acquire() {
		return ErrRunActive
	}
	defer a.release()
	if !a.o.Log.Interrupted() {
		return a.continueOwned(ctx)
	}
	return a.continueLoop(ctx)
}

// continueOwned is Continue for a caller that holds the run.
func (a *Agent) continueOwned(ctx context.Context) error {
	if a.Queued() == 0 {
		return nil
	}
	return a.continueLoop(ctx)
}

func (a *Agent) continueLoop(ctx context.Context) (err error) {
	ctx, finishTrace := a.startRunTrace(ctx)
	defer func() { finishTrace(err) }()
	a.emit(core.Event{Kind: core.EvRunStart})
	defer func() { a.emit(core.Event{Kind: core.EvRunEnd, Err: err}) }()
	defer a.endRun()
	defer func() { err = a.noteStop(ctx, err) }()
	a.beginGate(ctx)
	defer a.noteGate()
	if stopped, err := a.replayCalls(ctx); err != nil || stopped {
		return err
	}
	return a.loop(ctx)
}

// replayCalls answers the calls of an interrupted reply that Log.Replays
// returns. A call whose tool is still replay-safe runs again like any call,
// through hooks, the read-only check, and a new intent; any other gets an
// unknown outcome. It reports whether a hook stopped the run.
func (a *Agent) replayCalls(ctx context.Context) (bool, error) {
	calls := a.o.Log.Replays()
	if len(calls) == 0 {
		return false, nil
	}
	a.specs() // takes the tool snapshot that a.tool looks in
	var rerun []core.Block
	for _, c := range calls {
		if t, ok := a.tool(c.Name); ok && core.ReplaySafe(t) {
			rerun = append(rerun, c)
			continue
		}
		msg := resultMessage(c, core.ErrorResult(session.UnknownOutcomeText))
		if err := a.o.Log.AppendDurable(session.Entry{Kind: session.KindMessage, Message: &msg}); err != nil {
			return false, err
		}
	}
	if len(rerun) == 0 {
		return false, nil
	}
	dir := a.dir()
	ctx = core.WithCwd(ctx, dir)
	env := a.o.Env
	env.Cwd = dir
	a.emit(core.Event{Kind: core.EvNotice, Text: fmt.Sprintf("Running %d read-only tool call(s) again: the interrupted run saved no result for them.", len(rerun))})
	a.waitGate()
	stop, err := a.runTools(ctx, env, rerun)
	if err != nil {
		return false, err
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if stop != "" {
		a.emit(core.Event{Kind: core.EvNotice, Text: "Stopped by hook: " + stop})
		return true, nil
	}
	return false, nil
}

// noteStop saves why a cancelled run ended, so a later open can tell an
// abort the user asked for, core.ErrAborted, from a shutdown.
func (a *Agent) noteStop(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	reason := session.StopInterrupted
	if errors.Is(context.Cause(ctx), core.ErrAborted) {
		reason = session.StopAborted
	}
	if serr := a.o.Log.MarkStopped(reason); serr != nil {
		return errors.Join(err, serr)
	}
	return err
}

// FinishPending runs the gate for work it left pending while subagents ran,
// when no run is in progress; with a run in progress it does nothing, since
// that run's end fires the gate. A failure is injected with source "check"
// and delivered by a continuation that keeps the run held.
func (a *Agent) FinishPending(ctx context.Context) error {
	if a.o.Gate == nil || !a.acquire() {
		return nil
	}
	defer a.release()
	a.mu.Lock()
	waits := a.gateWaits
	a.gateWaits = false
	a.mu.Unlock()
	if !waits || !a.o.Gate.Pending() {
		return nil
	}
	dir := a.dir()
	env := a.o.Env
	env.Cwd = dir
	in := a.o.Gate.Finish(core.WithCwd(ctx, dir), env, nil)
	a.injectGate(in)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if in.Text == "" {
		pending := a.o.Gate.Pending()
		a.mu.Lock()
		a.gateWaits = pending
		a.mu.Unlock()
		return nil
	}
	return a.continueOwned(ctx)
}

// acquire takes the run for Run, Continue, or FinishPending and reports
// whether it was free.
func (a *Agent) acquire() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active {
		return false
	}
	a.active = true
	return true
}

func (a *Agent) release() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.active = false
}

func (a *Agent) beginGate(ctx context.Context) {
	if a.o.Gate != nil {
		dir := a.dir()
		a.gateWait = a.o.Gate.Begin(core.WithCwd(ctx, dir), dir)
	}
}

// waitGate waits until the gate has its baseline, before a tool can edit.
func (a *Agent) waitGate() {
	if a.gateWait != nil {
		a.gateWait()
		a.gateWait = nil
	}
}

// noteGate hands the run's edits to the gate also when the run ended
// through a hook stop or an error, so later runs of the work still see them.
func (a *Agent) noteGate() {
	if a.o.Gate != nil {
		a.o.Gate.Note(a.Edited())
	}
}

// endRun tells every provider the loop used since the last call, once each,
// that the run ended.
func (a *Agent) endRun() {
	a.mu.Lock()
	used := a.used
	a.used = nil
	a.streak = 0
	a.errStreak = 0
	a.lastErrSig = ""
	a.sameErrCount = 0
	a.mu.Unlock()
	for _, p := range used {
		if e, ok := p.(core.RunEnder); ok {
			e.EndRun(a.o.Log.ID())
		}
	}
}

func (a *Agent) loop(ctx context.Context) error { //nolint:gocognit // legacy state machine kept intact
	a.mu.Lock()
	a.edited, a.lines = nil, nil
	a.gateWaits = false
	a.mu.Unlock()
	stops, replies, lengthContinues, emptyRetries := 0, 0, 0, 0
	for {
		dir := a.dir()
		if a.o.Workdir != nil && dir != a.o.Log.Cwd() {
			if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
				if _, err := a.o.Workdir.Change(a.o.Log.Cwd(), true); err != nil {
					return err
				}
				a.emit(core.Event{Kind: core.EvNotice, Text: "Working directory no longer exists: " + dir + ". Returning to " + a.o.Log.Cwd() + "."})
				dir = a.dir()
			}
		}
		ctx := core.WithCwd(ctx, dir)
		env := a.o.Env
		env.Cwd = dir
		m := a.Model()
		a.mu.Lock()
		if a.used == nil {
			a.used = map[string]core.Provider{}
		}
		a.used[m.ProviderName] = m.Provider
		a.mu.Unlock()
		if a.o.Context != nil {
			if err := a.o.Context.Before(ctx, m); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
		}
		if err := a.deliver(ctx, false); err != nil {
			return err
		}
		if err := a.recordModel(m); err != nil {
			return err
		}
		if dir != a.o.Log.WorkingDir() {
			if err := a.o.Log.Append(session.Entry{Kind: session.KindCwd, Path: dir}); err != nil {
				return err
			}
		}
		overflowTried := false
		reply, err := a.request(ctx, m)
		for err != nil && a.o.Context != nil && isOverflow(err) && ctx.Err() == nil {
			if overflowTried {
				return fmt.Errorf("%w %v", ErrOverflowRecovery, err)
			}
			overflowTried = true
			if oerr := a.o.Context.Overflow(ctx, m); oerr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("%w %v; %v", ErrOverflowRecovery, err, oerr)
			}
			reply, err = a.request(ctx, m)
		}
		if err != nil {
			return err
		}
		replies++
		limited := a.o.MaxTurns > 0 && replies >= a.o.MaxTurns
		calls := toolCalls(reply)
		if len(calls) == 0 {
			if reply.StopReason == core.StopLength && lengthContinues < 2 {
				lengthContinues++
				a.Inject("loop", "Your previous response was truncated by the output token limit. Continue from where you left off.")
				if limited {
					return ErrTurnLimit
				}
				continue
			}
			if strings.TrimSpace(reply.Text()) == "" && reply.StopReason != core.StopAborted && emptyRetries < 1 {
				emptyRetries++
				a.Inject("loop", "Your previous reply was empty. Either call a tool to make progress or give your answer.")
				if limited {
					return ErrTurnLimit
				}
				continue
			}
			lengthContinues, emptyRetries = 0, 0
			if a.Queued() > 0 || a.promoteFollowUp() {
				if limited {
					return ErrTurnLimit
				}
				continue
			}
			if a.o.Hooks != nil {
				reason := a.o.Hooks.Stop(ctx, reply.Text(), stops > 0)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if reason != "" && stops < maxStopContinues {
					stops++
					a.Inject("hook:Stop", reason)
					if limited {
						return ErrTurnLimit
					}
					continue
				}
			}
			if a.Queued() > 0 || a.promoteFollowUp() {
				if limited {
					return ErrTurnLimit
				}
				continue
			}
			if a.o.Gate != nil {
				in := a.o.Gate.Finish(ctx, env, a.Edited())
				a.injectGate(in)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if in.Text == "" && a.o.Gate.Pending() {
					a.mu.Lock()
					a.gateWaits = true
					a.mu.Unlock()
				}
				if in.Text != "" {
					if limited {
						return ErrTurnLimit
					}
					continue
				}
			}
			return nil
		}
		lengthContinues, emptyRetries = 0, 0
		a.waitGate()
		var stop string
		if reply.StopReason == core.StopLength {
			for _, r := range a.truncatedResults(ctx, calls) {
				if err := a.o.Log.Append(r); err != nil {
					return err
				}
			}
		} else if stop, err = a.runTools(ctx, env, calls); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if stop != "" {
			a.emit(core.Event{Kind: core.EvNotice, Text: "Stopped by hook: " + stop})
			return nil
		}
		if limited {
			return ErrTurnLimit
		}
	}
}

func isOverflow(err error) bool {
	var pe *core.ProviderError
	return errors.As(err, &pe) && pe.Kind == core.ErrContextOverflow
}

// request streams one reply with Stream and appends it. On cancellation
// the partial reply is kept as aborted.
func (a *Agent) request(ctx context.Context, m Model) (core.Message, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var epoch string
	if e, ok := a.o.Log.LastCompaction(); ok {
		epoch = e.ID
	}
	req := core.Request{
		Epoch:     epoch,
		Model:     m.ID,
		System:    a.o.System(),
		Messages:  a.o.Log.Messages(),
		Tools:     a.specs(),
		Thinking:  m.Thinking,
		SessionID: a.o.Log.ID(),
		LoadBlob:  a.o.Log.Blobs().Get,
	}
	var (
		spanCtx = ctx
		span    *trace.Span
		rec     = a.recorder()
	)
	if rec != nil {
		attrs := []trace.Attr{
			trace.String(trace.AttrGenAIOperation, "chat"),
			trace.String(trace.AttrGenAIProvider, m.ProviderName),
			trace.String(trace.AttrGenAIRequestModel, m.ID),
			trace.String(trace.AttrAxonSessionID, a.o.Log.ID()),
		}
		if m.Thinking != "" {
			attrs = append(attrs, trace.String(trace.AttrAxonThinking, m.Thinking))
		}
		spanCtx, span = rec.Start(ctx, "chat "+m.ID, trace.KindClient, attrs...)
	}
	req.Traceparent = trace.TraceparentFromContext(spanCtx)
	began := time.Now()
	retries := 0
	emit := func(ev core.Event) {
		if ev.Kind == core.EvRetry {
			retries++
			var tid, sid, pid string
			if span != nil {
				tid, sid, pid = span.TraceID, span.SpanID, span.ParentSpanID
			}
			_ = a.o.Log.Append(session.Entry{
				Kind:         session.KindRetry,
				Provider:     m.ProviderName,
				Model:        m.ID,
				Text:         ev.Text,
				ElapsedMS:    ev.Delay.Milliseconds(),
				TraceID:      tid,
				SpanID:       sid,
				ParentSpanID: pid,
			})
		}
		a.emit(ev)
	}
	reply, err := Stream(spanCtx, m.Provider, req, emit)
	elapsedMS := time.Since(began).Milliseconds()
	if rec != nil && span != nil {
		var endAttrs []trace.Attr
		if retries > 0 {
			endAttrs = append(endAttrs, trace.Int(trace.AttrAxonRetryAttempt, retries))
		}
		if reply.StopReason != "" {
			endAttrs = append(endAttrs, trace.String(trace.AttrGenAIFinishReason, string(reply.StopReason)))
		}
		if u := reply.Usage; u != nil {
			endAttrs = append(endAttrs,
				trace.Int(trace.AttrGenAIInputTokens, u.Input),
				trace.Int(trace.AttrGenAIOutputTokens, u.Output),
				trace.Int(trace.AttrGenAICacheReadTokens, u.CacheRead),
				trace.Int(trace.AttrGenAICacheCreationTokens, u.CacheWrite),
			)
			if u.Cost > 0 {
				endAttrs = append(endAttrs, trace.Float64(trace.AttrAxonCostUSD, u.Cost))
			}
		}
		spanErr := err
		if spanErr == nil && ctx.Err() != nil {
			spanErr = ctx.Err()
		}
		rec.End(span, spanErr, endAttrs...)
	}
	if ctx.Err() != nil {
		return core.Message{}, a.keepAborted(reply, m, ctx.Err())
	}
	if err != nil {
		return core.Message{}, err
	}
	reply.Provider, reply.Model, reply.Thinking = m.ProviderName, m.ID, m.Thinking
	var tc trace.Context
	var parentSpanID string
	if span != nil {
		tc = span.Context()
		parentSpanID = span.ParentSpanID
	}
	off, err := a.appendTracedMessageAt(reply, tc, parentSpanID, elapsedMS)
	if err != nil {
		return core.Message{}, err
	}
	a.emit(core.Event{Kind: core.EvAssistant, Message: &reply, Offset: off})
	return reply, nil
}

// Stream sends req with p, retrying rate limits, server errors, and dropped
// connections as a run does (scenario 13), and emits EvDelta, EvRetry, and
// EvNotice through emit (which may be nil). It does not append to any log.
// On cancellation it returns the partial reply with ctx.Err().
func Stream(ctx context.Context, p core.Provider, req core.Request, emit func(core.Event)) (core.Message, error) {
	if emit == nil {
		emit = func(core.Event) {}
	}
	for attempt := 1; ; attempt++ {
		streamed := false
		reply, err := p.Stream(ctx, req, func(d core.Delta) {
			if d.Kind == core.DeltaNotice {
				emit(core.Event{Kind: core.EvNotice, Text: d.Text})
				return
			}
			streamed = true
			emit(core.Event{Kind: core.EvDelta, Delta: d})
		})
		if ctx.Err() != nil {
			return reply, ctx.Err()
		}
		if err == nil {
			reply.Role = core.RoleAssistant
			return reply, nil
		}
		var pe *core.ProviderError
		if !errors.As(err, &pe) || !retryable(pe.Kind) || attempt > maxRetries {
			return core.Message{}, err
		}
		delay := min(max(RetryBase()<<(attempt-1), pe.RetryAfter), maxRetryDelay)
		if streamed {
			emit(core.Event{Kind: core.EvNotice, Text: "The reply was interrupted; it restarts from the beginning."})
		}
		emit(core.Event{Kind: core.EvRetry, Delay: delay, Text: fmt.Sprintf("%v; retrying in %s (attempt %d of %d)", err, delay, attempt, maxRetries)})
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return core.Message{}, ctx.Err()
		case <-t.C:
		}
	}
}

func retryable(k core.ErrorKind) bool {
	return k == core.ErrRateLimit || k == core.ErrServer || k == core.ErrNetwork
}

// keepAborted appends the partial reply of a cancelled request when it holds
// text or complete tool calls, followed by an aborted result for each call.
func (a *Agent) keepAborted(reply core.Message, m Model, cause error) error {
	calls := toolCalls(reply)
	if reply.Text() == "" && len(calls) == 0 {
		return cause
	}
	reply.Role = core.RoleAssistant
	reply.Provider, reply.Model, reply.Thinking = m.ProviderName, m.ID, m.Thinking
	reply.StopReason = core.StopAborted
	off, err := a.appendMessageAt(reply)
	if err != nil {
		return errors.Join(cause, err)
	}
	a.emit(core.Event{Kind: core.EvAssistant, Message: &reply, Offset: off})
	for _, c := range calls {
		r := resultMessage(c, core.ErrorResult(session.AbortedText))
		if err := a.appendMessage(r); err != nil {
			return errors.Join(cause, err)
		}
	}
	return cause
}

func (a *Agent) specs() []core.ToolSpec {
	if a.o.Snapshot != nil {
		return a.takeSnapshot()
	}
	return modelSpecs(a.o.Tools)
}

func toolCalls(m core.Message) []core.Block {
	var calls []core.Block
	for _, b := range m.Blocks {
		if b.Type == core.BlockToolCall {
			calls = append(calls, b)
		}
	}
	return calls
}

func resultMessage(call core.Block, r core.ToolResult) core.Message {
	blocks := r.Blocks
	if blocks == nil {
		blocks = []core.Block{}
	}
	return core.Message{Role: core.RoleTool, CallID: call.CallID, ToolName: call.Name, Blocks: blocks, IsError: r.IsError}
}

func (a *Agent) truncatedResults(ctx context.Context, calls []core.Block) []session.Entry {
	tc, _ := trace.FromContext(ctx)
	results := make([]session.Entry, len(calls))
	for i, c := range calls {
		c := c
		a.emit(core.Event{Kind: core.EvToolStart, Call: &c})
		msg := resultMessage(c, core.ErrorResult(fmt.Sprintf(
			"Tool call %q was not executed: the reply was truncated by the output token limit, so its arguments may be incomplete. Re-issue the tool call with complete arguments.", c.Name)))
		a.emit(core.Event{Kind: core.EvToolEnd, Call: &c, Message: &msg})
		results[i] = session.Entry{
			Kind:         session.KindMessage,
			Message:      &msg,
			TraceID:      tc.TraceID,
			ParentSpanID: tc.SpanID,
		}
	}
	return results
}

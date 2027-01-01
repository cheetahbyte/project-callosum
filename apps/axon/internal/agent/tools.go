package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/trace"
)

// callSlot is a call's place among the calls it runs with.
type callSlot struct {
	order  *batchOrder
	index  int
	nested bool // the tool may come from Options.Resolve
	// exclusive is set in a reply with a call to an exclusive tool: the call
	// reserves no file and runs after the previous call's end, after.
	exclusive bool
	after     <-chan struct{}
}

// outcome is what one call leaves for its caller.
type outcome struct {
	result       core.ToolResult
	context      []string // PreToolUse context, nested context, and the execution reminder
	post         ToolDecision
	reads        []bool // streak steps of the nested calls
	read         bool
	elapsed      time.Duration // from execution to the end of PostToolUse
	err          error         // the intent could not be saved, so the tool did not run
	intent       bool          // a nested call's intent was synced before it ran
	traceID      string
	spanID       string
	parentSpanID string
}

// resultBytes is the size of a result's text, which is what grows the context.
func resultBytes(r core.ToolResult) int {
	n := 0
	for _, b := range r.Blocks {
		n += len(b.Text)
	}
	return n
}

// Byte limits of the text a tool span exports.
const (
	spanErrorMax = 200
	spanInputMax = 300
)

// cutUTF8 returns s cut to at most max bytes at a rune boundary, and whether
// it was cut.
func cutUTF8(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit], true
}

// spanErrorText is the status message of a failed call's span: the Detail
// the tool gave, else the first non-empty line of the text the model receives.
// Detail may span lines; its first non-empty line is used.
func spanErrorText(r core.ToolResult) string {
	texts := []string{r.Detail}
	for _, b := range r.Blocks {
		texts = append(texts, b.Text)
	}
	for _, t := range texts {
		for _, line := range strings.Split(t, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				line, _ = cutUTF8(line, spanErrorMax)
				return strings.ToValidUTF8(line, "")
			}
		}
	}
	return "tool call failed"
}

// spanInput is a call's main argument for its span: the command of a bash
// call, the path of a file call, and nothing for any other tool.
func spanInput(name string, args json.RawMessage) string {
	var v struct {
		Command string `json:"command"`
		Path    string `json:"path"`
	}
	switch name {
	case "bash", "image", "read", "write", "edit", "ls":
	default:
		return ""
	}
	// A field of the wrong type leaves the others decoded, so the error is ignored.
	_ = json.Unmarshal(args, &v)
	in := v.Path
	if name == "bash" {
		in = v.Command
	}
	in, cut := cutUTF8(strings.ToValidUTF8(in, ""), spanInputMax)
	if cut {
		in += "…"
	}
	return in
}

// runCallIn runs one call: lookup, validation, PreToolUse with rewrite and
// re-validation, its turn in the slot's batch, execution, and PostToolUse.
// Every Stop a hook asks for goes to stop as it arises.
func (a *Agent) runCallIn(ctx context.Context, call core.Block, env core.ToolEnv, s callSlot, stop func(string)) (o outcome) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	defer s.order.decide(s.index, "")
	var (
		rec  = a.recorder()
		span *trace.Span
	)
	if rec != nil {
		ctx, span = rec.Start(ctx, "execute_tool "+call.Name, trace.KindInternal,
			trace.String(trace.AttrGenAIOperation, "execute_tool"),
			trace.String(trace.AttrGenAIToolName, call.Name),
			trace.String(trace.AttrGenAIToolCallID, call.CallID),
			trace.Bool(trace.AttrAxonToolNested, s.nested),
		)
		o.traceID = span.TraceID
		o.spanID = span.SpanID
		o.parentSpanID = span.ParentSpanID
	}
	t, args, failure := a.prepare(call, s.nested)
	defer func() {
		ran := args
		if ran == nil {
			ran = call.Args
		}
		o.read = check.IsReadCall(call.Name, ran)
		if rec != nil && span != nil {
			var spanErr error
			if o.result.IsError {
				spanErr = errors.New(spanErrorText(o.result))
			}
			attrs := []trace.Attr{
				trace.Bool(trace.AttrAxonToolRead, o.read),
				trace.Int(trace.AttrAxonResultBytes, resultBytes(o.result)),
			}
			if in := spanInput(call.Name, ran); in != "" {
				attrs = append(attrs, trace.String(trace.AttrAxonToolInput, in))
			}
			rec.End(span, spanErr, attrs...)
		}
	}()
	if failure != nil {
		o.result = *failure
		return o
	}
	fw, writer := t.(core.FileWriter)
	if s.exclusive || !writer {
		// No reservation to wait for, so later writers need not wait for this hook.
		fw = nil
		s.order.decide(s.index, "")
	}
	if ctx.Err() != nil {
		o.result = core.ErrorResult(session.AbortedText)
		return o
	}
	if a.o.Hooks != nil {
		d := a.o.Hooks.PreToolUse(ctx, call, args)
		if d.Stop != "" {
			stop(d.Stop)
		}
		o.context = d.Context
		switch {
		case d.Block != "":
			o.result = core.ErrorResult(d.Block)
			return o
		case d.Args != nil:
			v, err := tools.Validate(t.Spec().Schema, d.Args)
			if err != nil {
				o.result = invalidArguments(call.Name, err)
				return o
			}
			args = v
		}
	}
	release, ok := s.turn(ctx, fw, env, args)
	defer release()
	if !ok || ctx.Err() != nil {
		o.result = core.ErrorResult(session.AbortedText)
		return o
	}
	// A call's intent is synced before the tool runs, so a missing result
	// after a crash reads as unknown, never as not started. A nested call
	// records one only when its tool is not replay-safe, and only with a log.
	var intent *session.Entry
	switch {
	case !s.nested:
		intent = &session.Entry{Kind: session.KindToolIntent, CallID: call.CallID, Text: call.Name, Replay: core.ReplaySafe(t)}
	case a.o.Log != nil && !core.ReplaySafe(t):
		intent = &session.Entry{Kind: session.KindToolNested, Source: core.Parent(ctx), Path: call.CallID, Text: call.Name}
	}
	if intent != nil {
		intent.TraceID, intent.SpanID, intent.ParentSpanID = o.traceID, o.spanID, o.parentSpanID
		if err := a.o.Log.AppendDurable(*intent); err != nil {
			o.err = err
			o.result = core.ErrorResult("Tool not run: its start could not be saved: " + err.Error())
			return o
		}
		o.intent = s.nested
		if ctx.Err() != nil {
			o.result = core.ErrorResult(session.AbortedText)
			return o
		}
	}
	began := time.Now()
	r, reminder := a.execute(ctx, call, t, env, args)
	nestedContext, nestedStop, reads := a.takeNested(call.CallID)
	o.context = append(o.context, nestedContext...)
	if reminder != "" {
		o.context = append(o.context, reminder)
	}
	if nestedStop != "" {
		stop(nestedStop)
	}
	if a.o.Hooks != nil && ctx.Err() == nil {
		o.post = a.o.Hooks.PostToolUse(ctx, call, args, r)
		if o.post.Stop != "" {
			stop(o.post.Stop)
		}
	}
	o.result, o.reads, o.elapsed = r, reads, time.Since(began)
	return o
}

// turn waits until the call may run with its final arguments: after the
// previous call when s is exclusive, else after the earlier writers of the
// file fw writes, if any. ok is false when ctx ended first; release is
// called when the call is done.
func (s callSlot) turn(ctx context.Context, fw core.FileWriter, env core.ToolEnv, args json.RawMessage) (release func(), ok bool) {
	if fw == nil {
		return func() {}, waitFor(ctx, s.after)
	}
	prev, release, ok := s.order.reserve(ctx, s.index, fw.WritesFile(env, args))
	if !ok {
		return release, false
	}
	return release, waitFor(ctx, prev)
}

// waitFor waits for c, nil meaning no wait, and reports whether c came
// before ctx ended.
func waitFor(ctx context.Context, c <-chan struct{}) bool {
	if c == nil {
		return true
	}
	select {
	case <-c:
		return true
	case <-ctx.Done():
		return false
	}
}

// runTools runs the calls concurrently and appends each result to the log,
// synced, as soon as its call ends, so a finished call survives the process while a
// sibling still runs; the log keeps results in call order. EvToolEnd
// follows in call order once every call has ended. The calls form one batch: writers of one file run
// in call order after their PreToolUse hooks, and a reply with a call to an
// exclusive tool runs its calls one at a time after their hooks. After
// cancellation, calls that had not finished, or that ended in an error, get
// "Operation aborted". It returns the first Stop a hook asked for and the
// first append error, once every call has ended.
func (a *Agent) runTools(ctx context.Context, env core.ToolEnv, calls []core.Block) (string, error) {
	exclusive := false
	for _, c := range calls {
		a.emit(core.Event{Kind: core.EvToolStart, Call: &c})
		t, _ := a.tool(c.Name)
		if ex, ok := t.(core.Exclusive); ok && ex.Exclusive() {
			exclusive = true
		}
	}

	var (
		mu    sync.Mutex
		stop  string
		wg    sync.WaitGroup
		after <-chan struct{}
		order = newBatchOrder(a, len(calls))

		// endMu orders the appends and guards appendErr, the first append
		// error. ended[i] is written only by call i's goroutine.
		endMu     sync.Mutex
		appendErr error
		ended     = make([]core.Event, len(calls))
	)
	setStop := func(reason string) {
		mu.Lock()
		defer mu.Unlock()
		if stop == "" {
			stop = reason
		}
	}
	for i, c := range calls {
		s := callSlot{order: order, index: i, exclusive: exclusive, after: after}
		done := make(chan struct{})
		if exclusive {
			after = done
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(done)
			o := a.runCallIn(ctx, c, env, s, setStop)
			// A call that ended without running still ends after the one
			// before it, so the chain behind it holds.
			waitFor(ctx, s.after)
			// A tool that succeeds after the abort took effect, so its result
			// is kept; an error after the abort is taken as the tool giving up.
			kept := ctx.Err() == nil || !o.result.IsError
			endMu.Lock()
			defer endMu.Unlock()
			msg := a.finishCall(c, &o, kept)
			ended[i] = core.Event{Kind: core.EvToolEnd, Call: &c, Message: &msg, Elapsed: o.elapsed, Read: o.read, Change: o.result.Change}
			// Every result is attempted, so one failed append does not drop
			// the results of siblings that ran; the first error is kept.
			err := a.o.Log.AppendDurable(session.Entry{
				Kind:         session.KindMessage,
				Message:      &msg,
				ElapsedMS:    o.elapsed.Milliseconds(),
				TraceID:      o.traceID,
				SpanID:       o.spanID,
				ParentSpanID: o.parentSpanID,
			})
			if appendErr == nil {
				appendErr = cmp.Or(o.err, err)
			}
		}()
	}
	wg.Wait()
	for _, e := range ended {
		a.emit(e)
	}
	return stop, appendErr
}

// finishCall counts an ended call toward the read-only and error streaks,
// in the order calls end, and returns the result message the model gets:
// the outcome with its reminders when kept, else "Operation aborted".
func (a *Agent) finishCall(c core.Block, o *outcome, kept bool) core.Message {
	if !kept {
		return resultMessage(c, core.ErrorResult(session.AbortedText))
	}
	if s := a.countStreak(c.Name, o.read); s != "" {
		o.context = append(o.context, s)
	}
	if c.Name == "codemode" {
		// Only reset the read streak if a nested call wrote/edited;
		// do not count every internal read in a batch script separately.
		for _, read := range o.reads {
			if !read {
				a.streakStep(false)
				break
			}
		}
	} else {
		for _, read := range o.reads {
			if s := a.streakStep(read); s != "" {
				o.context = append(o.context, s)
			}
		}
	}
	if s := a.countErrorLoop(c.Name, string(c.Args), o.result.IsError); s != "" {
		o.context = append(o.context, s)
	}
	return resultMessage(c, withReminder(o.result, o.context, o.post))
}

// withReminder appends the hooks' context and PostToolUse feedback to r as
// one text block.
func withReminder(r core.ToolResult, pre []string, post ToolDecision) core.ToolResult {
	var parts []string
	for _, s := range append(append(append([]string(nil), pre...), post.Context...), post.Block) {
		if strings.TrimSpace(s) != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return r
	}
	blocks := make([]core.Block, 0, len(r.Blocks)+1)
	blocks = append(blocks, r.Blocks...)
	blocks = append(blocks, core.Block{Type: core.BlockText, Text: "<system-reminder>\n" + strings.Join(parts, "\n\n") + "\n</system-reminder>"})
	r.Blocks = blocks
	return r
}

// prepare looks up the tool and validates the arguments. A non-nil result
// is the error the model receives instead of running the tool.
func (a *Agent) prepare(c core.Block, nested bool) (core.Tool, json.RawMessage, *core.ToolResult) {
	t, ok := a.tool(c.Name)
	if !ok && nested && a.o.Resolve != nil {
		t, ok = a.o.Resolve(c.Name)
	}
	if !ok {
		r := core.ErrorResult(fmt.Sprintf("Tool %s not found", c.Name))
		return nil, nil, &r
	}
	if r, refused := a.refuseReadOnly(c.Name, t); refused {
		return nil, nil, &r
	}
	args, err := tools.Validate(t.Spec().Schema, c.Args)
	if err != nil {
		r := invalidArguments(c.Name, err)
		return nil, nil, &r
	}
	return t, args, nil
}

// refuseReadOnly is the result of a file-writing call in read-only mode.
func (a *Agent) refuseReadOnly(name string, t core.Tool) (core.ToolResult, bool) {
	if _, ok := t.(core.FileWriter); !ok || !a.ReadOnly() {
		return core.ToolResult{}, false
	}
	return core.ErrorResult("Read-only mode is on: " + name + " is refused. Ask the user to turn it off with /ro if a change is needed."), true
}

// streakNeutral are the calls that neither count toward nor reset the
// read-only streak.
var streakNeutral = map[string]bool{"codemode": true, "context_recall": true, "todo_write": true, "ask_parent": true, "get_subagent_result": true}

// countErrorLoop detects repeated failing tool calls (identical call failing
// 3+ times in a row, or 5+ consecutive tool errors) and returns a nudge so
// the model steps back instead of thrashing.
func (a *Agent) countErrorLoop(name, args string, isErr bool) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !isErr {
		a.errStreak = 0
		a.lastErrSig = ""
		a.sameErrCount = 0
		return ""
	}
	a.errStreak++
	sig := name + ":" + args
	if sig == a.lastErrSig {
		a.sameErrCount++
	} else {
		a.lastErrSig = sig
		a.sameErrCount = 1
	}
	if a.sameErrCount >= 3 && a.sameErrCount%3 == 0 {
		return fmt.Sprintf("The same %s call has failed %d times in a row. Stop retrying the same arguments; diagnose the root cause or try a different approach.", name, a.sameErrCount)
	}
	if a.errStreak >= 5 && a.errStreak%5 == 0 {
		return fmt.Sprintf("%d consecutive tool calls have failed. Step back, re-read the error messages carefully, and reconsider your approach.", a.errStreak)
	}
	return ""
}

// countStreak counts a finished call toward the read-only streak and returns
// the reminder when the streak reaches a multiple of Options.Streak.
func (a *Agent) countStreak(name string, read bool) string {
	if a.o.Streak <= 0 || streakNeutral[name] {
		return ""
	}
	return a.streakStep(read)
}

// noteStreak records a finished nested call's streak step under its parent,
// to be replayed at the parent's place in the reply; without a parent the
// step is counted at once.
func (a *Agent) noteStreak(parent, name string, read bool, note func(ToolDecision)) {
	if a.o.Streak <= 0 || streakNeutral[name] {
		return
	}
	if parent == "" {
		if s := a.streakStep(read); s != "" {
			note(ToolDecision{Context: []string{s}})
		}
		return
	}
	a.nestedMu.Lock()
	defer a.nestedMu.Unlock()
	s := a.nested[parent]
	if s == nil {
		s = &nestedState{}
		a.nested[parent] = s
	}
	s.reads = append(s.reads, read)
}

// streakStep counts a read toward the streak or resets it, and returns the
// reminder at each multiple of Options.Streak.
func (a *Agent) streakStep(read bool) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !read {
		a.streak = 0
		return ""
	}
	a.streak++
	if a.streak%a.o.Streak != 0 {
		return ""
	}
	return fmt.Sprintf("%d read-only calls in a row. Start the change or give the answer; if more reading is needed, say what is missing.", a.streak)
}

// maxChangedShown bounds the paths a read-only bash reminder lists.
const maxChangedShown = 20

// execute runs a prepared call. In read-only mode a bash call waits for the
// other bash calls and runs between two status snapshots; reminder is set
// when the command changed files.
func (a *Agent) execute(ctx context.Context, call core.Block, t core.Tool, env core.ToolEnv, args json.RawMessage) (r core.ToolResult, reminder string) {
	ctx = core.WithCall(ctx, call.CallID)
	// Checked again here because the mode may have changed while the call
	// waited for hooks, a file lock, or an exclusive call.
	if r, refused := a.refuseReadOnly(call.Name, t); refused {
		return r, ""
	}
	if call.Name != "bash" || !a.ReadOnly() {
		r = a.runCall(ctx, t, env, args)
		return r, a.fenceReminder(t, env, args, r)
	}
	select {
	case a.bashSlot <- struct{}{}:
	case <-ctx.Done():
		return core.ErrorResult(session.AbortedText), ""
	}
	defer func() { <-a.bashSlot }()
	before, ok := check.TakeSnapshot(ctx, env.Cwd)
	r = a.runCall(ctx, t, env, args)
	if !ok {
		return r, ""
	}
	after, ok := check.TakeSnapshot(ctx, env.Cwd)
	if !ok || after.Repo != before.Repo {
		return r, ""
	}
	changed := check.Changed(before, after)
	if len(changed) == 0 {
		return r, ""
	}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(args, &in)
	command, _, _ := strings.Cut(in.Command, "\n")
	a.emit(core.Event{Kind: core.EvNotice, Text: "`bash` changed files in read-only mode: " + command})
	shown := changed[:min(len(changed), maxChangedShown)]
	list := strings.Join(shown, ", ")
	if n := len(changed) - len(shown); n > 0 {
		list += fmt.Sprintf(", and %d more", n)
	}
	return r, "Files changed while this command ran in read-only mode: " + list + ". Read-only mode is on: stop changing files, and ask the user to turn it off with /ro if a change is needed."
}

// fenceReminder is the reminder for a successful file-writing call outside
// the fence, once per path per fence.
func (a *Agent) fenceReminder(t core.Tool, env core.ToolEnv, args json.RawMessage, r core.ToolResult) string {
	fw, ok := t.(core.FileWriter)
	if r.IsError || !ok {
		return ""
	}
	a.mu.Lock()
	f := a.fence
	a.mu.Unlock()
	path := fw.WritesFile(env, args)
	if f == nil || path == "" {
		return ""
	}
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if f.Contains(path) {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fence != f || a.fenced[path] {
		return ""
	}
	if a.fenced == nil {
		a.fenced = map[string]bool{}
	}
	a.fenced[path] = true
	return fmt.Sprintf("`%s` is outside the Files line of Task %d in %s. Record a deviation in the plan.", repoRelative(f.Repo, path), f.Task, repoRelative(f.Repo, f.Plan))
}

// repoRelative shows p relative to repo when it lies inside it.
func repoRelative(repo, p string) string {
	if rel, err := filepath.Rel(repo, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rel
	}
	return p
}

func invalidArguments(name string, err error) core.ToolResult {
	return core.ErrorResult(fmt.Sprintf("Invalid arguments for tool %s: %v", name, err))
}

func runTool(ctx context.Context, t core.Tool, env core.ToolEnv, args []byte) (r core.ToolResult) {
	defer func() {
		if p := recover(); p != nil {
			r = core.ErrorResult(fmt.Sprintf("tool %s panicked: %v", t.Spec().Name, p))
		}
	}()
	return t.Run(ctx, env, args)
}

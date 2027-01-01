package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// nestedState is what the calls nested under one running call leave for it.
type nestedState struct {
	count   int
	context []string
	stop    string
	// reads are the streak steps of the nested calls in the order they
	// finished, replayed at the parent call's place in the reply.
	reads []bool
}

// takeNested returns and forgets what nested calls left for call id.
func (a *Agent) takeNested(id string) (context []string, stop string, reads []bool) {
	a.nestedMu.Lock()
	defer a.nestedMu.Unlock()
	s := a.nested[id]
	delete(a.nested, id)
	if s == nil {
		return nil, "", nil
	}
	return s.context, s.stop, s.reads
}

// Specs lists the tools of the agent, or of its current request under
// Options.Snapshot.
func (a *Agent) Specs() []core.ToolSpec {
	if a.o.Snapshot != nil {
		if s := a.snap.Load(); s != nil {
			return s.specs
		}
		return nil
	}
	specs := make([]core.ToolSpec, 0, len(a.o.Tools))
	for _, t := range a.o.Tools {
		specs = append(specs, t.Spec())
	}
	return specs
}

// Call runs one tool call under the call that runs in ctx, as a batch of
// one, with the same validation, hooks, and write ordering as a call of the
// model. Hook context and stop decisions are kept for the parent call.
func (a *Agent) Call(ctx context.Context, name string, args json.RawMessage) core.ToolResult {
	parent := core.CallID(ctx)
	return a.callNested(ctx, parent, a.nestedID(parent), name, args, newBatchOrder(a, 1), 0)
}

// CallBatch runs calls like Call, at most maxConcurrent at a time from
// PreToolUse to PostToolUse, and returns one result per call in input order.
// Calls that write one file after PreToolUse run in input order.
func (a *Agent) CallBatch(ctx context.Context, calls []core.NestedCall, maxConcurrent int) []core.ToolResult {
	results := make([]core.ToolResult, len(calls))
	parent := core.CallID(ctx)
	order := newBatchOrder(a, len(calls))
	slots := make(chan struct{}, max(maxConcurrent, 1))
	var wg sync.WaitGroup
	for i, c := range calls {
		if ctx.Err() == nil {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
			}
		}
		// select may take a free slot although ctx is already done.
		if ctx.Err() != nil {
			for j := i; j < len(calls); j++ {
				results[j] = core.ErrorResult(session.AbortedText)
			}
			break
		}
		id := a.nestedID(parent)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = a.callNested(ctx, parent, id, c.Name, c.Args, order, i)
		}()
	}
	wg.Wait()
	return results
}

// nestedID numbers the next call nested under parent.
func (a *Agent) nestedID(parent string) string {
	a.nestedMu.Lock()
	s := a.nested[parent]
	if s == nil {
		s = &nestedState{}
		a.nested[parent] = s
	}
	s.count++
	n := s.count
	a.nestedMu.Unlock()
	if parent == "" {
		return strconv.Itoa(n)
	}
	return parent + "." + strconv.Itoa(n)
}

// callNested runs one nested call with its events. With a log, a call to a
// tool that is not replay-safe is recorded, synced, by runCallIn right
// before it runs, and again here when it ends, so that after a crash the
// log tells the calls that ended from the ones whose outcome is unknown;
// the call does not run when its intent cannot be recorded. An outcome the
// log cannot take is reported to the parent call as context.
func (a *Agent) callNested(ctx context.Context, parent, id, name string, args json.RawMessage, order *batchOrder, index int) core.ToolResult {
	call := core.Block{Type: core.BlockToolCall, CallID: id, Name: name, Args: args}
	a.emit(core.Event{Kind: core.EvToolStart, Call: &call, Parent: parent})
	began := time.Now()
	env := a.o.Env
	if dir := core.Cwd(ctx); dir != "" {
		env.Cwd = dir
	}
	note := func(d ToolDecision) {
		if len(d.Context) == 0 && d.Stop == "" {
			return
		}
		a.nestedMu.Lock()
		defer a.nestedMu.Unlock()
		s := a.nested[parent]
		if s == nil {
			s = &nestedState{}
			a.nested[parent] = s
		}
		s.context = append(s.context, d.Context...)
		if s.stop == "" {
			s.stop = d.Stop
		}
	}
	slot := callSlot{order: order, index: index, nested: true}
	o := a.runCallIn(core.WithParent(ctx, parent), call, env, slot, func(reason string) { note(ToolDecision{Stop: reason}) })
	extra := append([]string{}, o.context...)
	extra = append(extra, o.post.Context...)
	if o.post.Block != "" {
		extra = append(extra, o.post.Block)
	}
	r := o.result
	if ctx.Err() != nil && r.IsError && o.err == nil {
		r = core.ErrorResult(session.AbortedText)
	}
	m := resultMessage(call, r)
	elapsed := time.Since(began)
	if a.o.Log != nil {
		passed := !r.IsError
		save := a.o.Log.Append
		if o.intent {
			save = a.o.Log.AppendDurable
		}
		err := save(session.Entry{
			Kind:         session.KindToolNested,
			Source:       parent,
			Path:         id,
			Text:         name,
			Passed:       &passed,
			ElapsedMS:    elapsed.Milliseconds(),
			TraceID:      o.traceID,
			SpanID:       o.spanID,
			ParentSpanID: o.parentSpanID,
		})
		if err != nil {
			extra = append(extra, "The session log could not record the end of nested call "+id+" ("+name+"): "+err.Error())
		}
	}
	note(ToolDecision{Context: extra})
	a.noteStreak(parent, name, o.read, note)
	a.emit(core.Event{Kind: core.EvToolEnd, Call: &call, Message: &m, Elapsed: elapsed, Parent: parent, Read: o.read, Change: r.Change})
	return r
}

// runCall runs a tool call and records the change of a successful
// file-writing call for Edited and LineCounts.
func (a *Agent) runCall(ctx context.Context, t core.Tool, env core.ToolEnv, args json.RawMessage) core.ToolResult {
	r := runTool(ctx, t, env, args)
	if z := r.Compress; z != nil {
		_ = a.o.Log.Append(session.Entry{Kind: session.KindCompress, Text: z.Parser, Source: z.Version, Path: z.Path, RawBytes: z.RawBytes, SentBytes: z.SentBytes, Fallback: z.Fallback, ElapsedMS: z.Elapsed.Milliseconds()})
	}
	c := r.Change
	if !r.IsError && c != nil && c.Written != "" && env.Observe != nil {
		env.Observe.Changed(c.Written)
	}
	if r.IsError || c == nil || c.Path == "" {
		return r
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.edited, c.Path) {
		a.edited = append(a.edited, c.Path)
	}
	if a.lines == nil {
		a.lines = map[string][2]int{}
	}
	n := a.lines[c.Path]
	a.lines[c.Path] = [2]int{n[0] + c.Added, n[1] + c.Removed}
	return r
}

// Edited returns the paths that successful file-writing calls of the
// current or last Run or Continue changed, nested calls included.
func (a *Agent) Edited() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.edited...)
}

// LineCounts maps each path in Edited to the lines its calls added and
// removed, as each call's ToolResult.Change reports them.
func (a *Agent) LineCounts() map[string][2]int {
	a.mu.Lock()
	defer a.mu.Unlock()
	counts := make(map[string][2]int, len(a.lines))
	for p, n := range a.lines {
		counts[p] = n
	}
	return counts
}

var _ core.Nested = (*Agent)(nil)

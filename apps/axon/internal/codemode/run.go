package codemode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"github.com/cheetahbyte/axon/internal/core"
	sessionlog "github.com/cheetahbyte/axon/internal/session"
)

const (
	maxConcurrentCalls = 16
	maxSteps           = 10_000_000
	maxOutputChars     = 16 << 20
	maxOutputItems     = 100000
	defaultSearchLimit = 10
	callWaitOnEnd      = 10 * time.Second
	scriptFile         = "script"
)

var fileOptions = syntax.FileOptions{While: true, TopLevelControl: true, GlobalReassign: true, Recursion: true}

// Host is what a script can reach.
type Host interface {
	Tools() []string                                                                                // names for ALL_TOOLS
	Call(ctx context.Context, name string, args json.RawMessage) (value json.RawMessage, err error) // err: the error value's message
	Batch(ctx context.Context, calls []core.NestedCall) []CallResult
	Search(ctx context.Context, query, namespace string, limit int) (json.RawMessage, error)
	Describe(ctx context.Context, name string) (json.RawMessage, error)
	DescribeNamespace(ctx context.Context, name string) (string, error)
	Load(key string) (json.RawMessage, bool)
}

// CallResult is the outcome of one call of a batch: a value, or the error
// the script receives as an error value.
type CallResult struct {
	Value json.RawMessage
	Err   error
}

// StoreSizer is implemented by a Host that knows the total size of the values already stored, so
// that `store` can enforce the total limit across scripts.
type StoreSizer interface{ StoredSize() int }

var (
	errExit        = errors.New("exit")
	errInterrupted = errors.New("interrupted while waiting for a tool call")
)

// Run executes code as a Starlark file with fresh globals. Host calls run on
// Go goroutines that see only JSON; their results are converted on the
// calling goroutine. stored holds the values a successful script stored.
func (e *Engine) Run(ctx context.Context, code string, o Options, h Host) (out Output, stored map[string]json.RawMessage) {
	start := time.Now()
	defer func() { out.Wall = time.Since(start) }()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if o.Timeout > 0 {
		var c2 context.CancelFunc
		runCtx, c2 = context.WithTimeout(runCtx, o.Timeout)
		defer c2()
	}
	warn := &warnings{}
	toolCtx, toolCancel := context.WithCancel(context.WithValue(runCtx, warnKey{}, warn))
	defer toolCancel()

	r := &run{
		host:       h,
		dispatch:   &dispatcher{host: h, ctx: toolCtx},
		stop:       runCtx.Done(),
		writes:     map[string]json.RawMessage{},
		writeChars: map[string]int{},
	}
	// The host's getters can wait for a lock behind a store commit in disk I/O,
	// so they run on the dispatcher like any host call.
	err := errInterrupted
	var setup error
	if pre, ok := r.dispatch.run(r.stop, startState); ok {
		if setup = pre.err; setup == nil {
			r.storeTotal = pre.count
			err = r.exec(runCtx, code, pre.names)
		}
	}
	aborted, late := ctx.Err() != nil, runCtx.Err() != nil
	toolCancel()
	r.dispatch.wait()

	out = r.output(warn.close())
	switch {
	case aborted:
		out.Kind, out.Err = "aborted", "script aborted"
	case late:
		out.Kind, out.Err = "timeout", "script exceeded its time limit of "+o.Timeout.String()
	case setup != nil:
		out.Kind, out.Err = "script", "the script could not start: "+setup.Error()
	case err != nil && !r.exited:
		out.Kind, out.Err = "script", r.describe(err)
	case len(r.writes) > 0:
		return out, r.writes
	}
	return out, nil
}

func startState(_ context.Context, h Host) hostResult {
	res := hostResult{names: h.Tools()}
	if z, ok := h.(StoreSizer); ok {
		res.count = z.StoredSize()
	}
	return res
}

// exec evaluates code on a fresh thread whose cancellation follows runCtx.
func (r *run) exec(runCtx context.Context, code string, names []string) error {
	thread := &starlark.Thread{Name: "codemode", Print: r.print}
	thread.SetMaxExecutionSteps(maxSteps)
	thread.OnMaxSteps = func(t *starlark.Thread) {
		r.exhausted = true
		t.Cancel("too many steps")
	}
	r.thread = thread

	stopWatch := make(chan struct{})
	var watch sync.WaitGroup
	watch.Add(1)
	go func() {
		defer watch.Done()
		select {
		case <-runCtx.Done():
			thread.Cancel("cancelled")
		case <-stopWatch:
		}
	}()
	pre := r.predeclared(names)
	prog, err := compileScript(runCtx, code, pre.Has)
	if err == nil {
		globals, initErr := prog.Init(thread, pre)
		globals.Freeze()
		err = initErr
	}
	close(stopWatch)
	watch.Wait()
	return err
}

// run is the state of one script. Only the goroutine that evaluates the
// script touches it.
type run struct {
	host     Host
	dispatch *dispatcher
	stop     <-chan struct{}
	thread   *starlark.Thread

	items      []Item
	outChars   int
	console    []string
	outputErr  error
	exited     bool
	exhausted  bool
	failed     int
	writes     map[string]json.RawMessage
	writeChars map[string]int
	storeTotal int
}

func (r *run) predeclared(names []string) starlark.StringDict {
	all := make(starlark.Tuple, len(names))
	for i, n := range names {
		all[i] = starlark.String(n)
	}
	all.Freeze()
	return starlark.StringDict{
		"tools":              &toolsValue{r: r, names: names},
		"ALL_TOOLS":          all,
		"json":               jsonModule,
		"re":                 reModule,
		"text":               starlark.NewBuiltin("text", r.text),
		"image":              starlark.NewBuiltin("image", r.image),
		"exit":               starlark.NewBuiltin("exit", r.exit),
		"store":              starlark.NewBuiltin("store", r.store),
		"load_value":         starlark.NewBuiltin("load_value", r.loadValue),
		"parallel":           starlark.NewBuiltin("parallel", r.parallel),
		"search_tools":       starlark.NewBuiltin("search_tools", r.searchTools),
		"describe_tool":      starlark.NewBuiltin("describe_tool", r.describeTool),
		"describe_namespace": starlark.NewBuiltin("describe_namespace", r.describeNamespace),
	}
}

func (r *run) output(warnings []string) Output {
	out := Output{Items: r.items, Console: r.console}
	for _, w := range warnings {
		out.Console = append(out.Console, "warning: "+w)
	}
	if r.failed > 0 {
		calls := "calls"
		if r.failed == 1 {
			calls = "call"
		}
		out.Console = append(out.Console, fmt.Sprintf("warning: %d tool %s failed and returned an error value", r.failed, calls))
	}
	return out
}

// describe words a script failure with the line of the script it happened on.
func (r *run) describe(err error) string {
	var (
		msg, advice string
		line        int32
		se          syntax.Error
		re          resolve.ErrorList
		ee          *starlark.EvalError
	)
	switch {
	case errors.As(err, &se):
		msg, line, advice = se.Msg, se.Pos.Line, syntaxHint(se.Msg)
		if strings.HasPrefix(msg, "load statement must import") {
			advice = loadHint
		}
	case errors.As(err, &re):
		msg, line = re[0].Msg, re[0].Pos.Line
		if strings.HasPrefix(msg, "return statement not within a function") {
			advice = returnHint
		}
	case errors.As(err, &ee):
		msg = ee.Msg
		for _, f := range ee.CallStack {
			if f.Pos.Filename() == scriptFile {
				line = f.Pos.Line
			}
		}
		switch {
		case r.outputErr != nil:
			msg = r.outputErr.Error()
		case r.exhausted:
			msg = fmt.Sprintf("script exceeded its budget of %d execution steps", maxSteps)
		case strings.Contains(msg, "load not implemented"):
			advice = importHint
		}
	default:
		msg = err.Error()
	}
	if line > 0 {
		msg += fmt.Sprintf(" (line %d)", line)
	}
	if advice != "" {
		msg += "\nHint: " + advice
	}
	return msg
}

func (r *run) print(_ *starlark.Thread, msg string) {
	if r.exited || r.outputErr != nil {
		return
	}
	if err := r.charge(len(msg)); err != nil {
		r.outputErr = err
		r.thread.Cancel(err.Error())
		return
	}
	r.console = append(r.console, msg)
}

func (r *run) charge(n int) error {
	if r.outChars+n > maxOutputChars {
		return fmt.Errorf("script output exceeds %d MiB", maxOutputChars>>20)
	}
	r.outChars += n
	return nil
}

func (r *run) addItem(it Item, size int) error {
	if len(r.items) >= maxOutputItems {
		return fmt.Errorf("script output exceeds %d items", maxOutputItems)
	}
	if err := r.charge(size); err != nil {
		return err
	}
	r.items = append(r.items, it)
	return nil
}

// interrupted reports whether the script was cancelled or ran out of time,
// so that a failed host call is not handed to the script as an error value.
func (r *run) interrupted() bool {
	select {
	case <-r.stop:
		return true
	default:
		return false
	}
}

// callHost runs f on the dispatcher and returns its result, or errInterrupted.
func (r *run) callHost(f func(ctx context.Context, h Host) hostResult) (hostResult, error) {
	res, ok := r.dispatch.run(r.stop, f)
	if !ok || r.interrupted() {
		return hostResult{}, errInterrupted
	}
	return res, nil
}

// value converts a host result into what the script receives.
func (r *run) value(raw json.RawMessage, err error) (starlark.Value, error) {
	if err != nil {
		msg := err.Error()
		if msg == "" {
			msg = "call failed"
		}
		return &errorValue{msg: msg}, nil
	}
	if len(raw) > 0 && !json.Valid(raw) {
		return &errorValue{msg: "the host returned a value that is not JSON"}, nil
	}
	return decodeJSON(r.thread, raw)
}

func (r *run) callTool(name string, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var d *starlark.Dict
	if err := starlark.UnpackPositionalArgs("tools."+name, args, kwargs, 1, &d); err != nil {
		return nil, err
	}
	raw, err := encodeJSON(r.thread, d)
	if err != nil {
		return nil, fmt.Errorf("tools.%s: %v", name, err)
	}
	res, err := r.callHost(func(ctx context.Context, h Host) hostResult {
		v, err := h.Call(ctx, name, json.RawMessage(raw))
		return hostResult{raw: v, err: err}
	})
	if err != nil {
		return nil, err
	}
	if res.err != nil {
		r.failed++
	}
	return r.value(res.raw, res.err)
}

func (r *run) parallel(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var list *starlark.List
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &list); err != nil {
		return nil, err
	}
	calls, err := nestedCalls(r.thread, list)
	if err != nil {
		return nil, err
	}
	if len(calls) == 0 {
		return starlark.NewList(nil), nil
	}
	res, err := r.callHost(func(ctx context.Context, h Host) hostResult {
		return hostResult{batch: h.Batch(ctx, calls)}
	})
	if err != nil {
		return nil, err
	}
	if len(res.batch) != len(calls) {
		return nil, fmt.Errorf("parallel: got %d results for %d calls", len(res.batch), len(calls))
	}
	values := make([]starlark.Value, len(calls))
	for i, c := range res.batch {
		if c.Err != nil {
			r.failed++
		}
		if values[i], err = r.value(c.Value, c.Err); err != nil {
			return nil, err
		}
	}
	return starlark.NewList(values), nil
}

func (r *run) searchTools(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var (
		query     string
		limit                    = defaultSearchLimit
		namespace starlark.Value = starlark.None
	)
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "query", &query, "limit?", &limit, "namespace?", &namespace); err != nil {
		return nil, err
	}
	ns := ""
	if namespace != starlark.None {
		s, ok := starlark.AsString(namespace)
		if !ok {
			return nil, fmt.Errorf("search_tools: namespace is a %s, want a string or None", namespace.Type())
		}
		ns = s
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	res, err := r.callHost(func(ctx context.Context, h Host) hostResult {
		v, err := h.Search(ctx, query, ns, limit)
		if err == nil && len(v) == 0 {
			v = json.RawMessage("[]")
		}
		return hostResult{raw: v, err: err}
	})
	if err != nil {
		return nil, err
	}
	return r.value(res.raw, res.err)
}

func (r *run) describeTool(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &name); err != nil {
		return nil, err
	}
	res, err := r.callHost(func(ctx context.Context, h Host) hostResult {
		v, err := h.Describe(ctx, name)
		return hostResult{raw: v, err: err}
	})
	if err != nil {
		return nil, err
	}
	return r.value(res.raw, res.err)
}

func (r *run) describeNamespace(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &name); err != nil {
		return nil, err
	}
	res, err := r.callHost(func(ctx context.Context, h Host) hostResult {
		text, err := h.DescribeNamespace(ctx, name)
		return hostResult{text: text, err: err}
	})
	if err != nil {
		return nil, err
	}
	if res.err != nil {
		return r.value(nil, res.err)
	}
	return starlark.String(res.text), nil
}

func (r *run) text(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var v starlark.Value
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &v); err != nil {
		return nil, err
	}
	s, ok := starlark.AsString(v)
	if !ok {
		var err error
		if s, err = encodeJSON(r.thread, v); err != nil {
			return nil, fmt.Errorf("text: %v", err)
		}
	}
	return starlark.None, r.addItem(Item{Text: s}, len(s))
}

const imageUsage = `image: want a "data:image/...;base64," string or an image value {"type": "image", "mime": ..., "data": ...}`

func (r *run) image(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var v starlark.Value
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &v); err != nil {
		return nil, err
	}
	var mime, data string
	switch x := v.(type) {
	case starlark.String:
		rest, ok := strings.CutPrefix(string(x), "data:")
		m, d, found := strings.Cut(rest, ";base64,")
		if !ok || !found || m == "" || strings.ContainsAny(m, ";,") {
			return nil, errors.New(imageUsage)
		}
		mime, data = m, d
	case *starlark.Dict:
		field := func(k string) string {
			f, _, _ := x.Get(starlark.String(k))
			s, _ := starlark.AsString(f)
			return s
		}
		if field("type") != "image" || field("data") == "" {
			return nil, errors.New(imageUsage)
		}
		mime, data = field("mime"), field("data")
		if mime == "" {
			mime = field("mimeType")
		}
	default:
		return nil, errors.New(imageUsage)
	}
	if !strings.HasPrefix(mime, "image/") {
		return nil, fmt.Errorf("image: %q is not an image type", mime)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 {
		return nil, errors.New("image: data is not valid base64")
	}
	return starlark.None, r.addItem(Item{Image: raw, Mime: mime}, len(raw))
}

func (r *run) exit(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 0); err != nil {
		return nil, err
	}
	r.exited = true
	return nil, errExit
}

func (r *run) storedChars(key string) (int, error) {
	if n, ok := r.writeChars[key]; ok {
		return n, nil
	}
	res, err := r.callHost(func(_ context.Context, h Host) hostResult {
		v, _ := h.Load(key)
		return hostResult{count: utf8.RuneCount(v)}
	})
	return res.count, err
}

// store stages value, counted as the session log persists it; the commit
// checks the limits again against the values stored by then.
func (r *run) store(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var (
		key   string
		value starlark.Value
	)
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 2, &key, &value); err != nil {
		return nil, err
	}
	if key == "" {
		return nil, errors.New("store: the key must be a non-empty string")
	}
	s, err := encodeJSON(r.thread, value)
	if err != nil {
		return nil, fmt.Errorf("store: %v", err)
	}
	v, n, err := sessionlog.NormalizeStoreValue(json.RawMessage(s))
	if err != nil {
		return nil, errors.New("store: the value is not JSON")
	}
	if n > sessionlog.MaxStoreValueChars {
		return nil, fmt.Errorf("store: value of %d characters exceeds the limit of %d", n, sessionlog.MaxStoreValueChars)
	}
	old, err := r.storedChars(key)
	if err != nil {
		return nil, err
	}
	total := r.storeTotal - old + n
	// A store that already holds too much may shrink step by step; the commit
	// checks that the final total fits.
	if total > sessionlog.MaxStoreTotalChars && total >= r.storeTotal {
		return nil, fmt.Errorf("store: stored values would exceed %d characters in total", sessionlog.MaxStoreTotalChars)
	}
	r.storeTotal = total
	r.writes[key] = v
	r.writeChars[key] = n
	return starlark.None, nil
}

func (r *run) loadValue(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var key string
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &key); err != nil {
		return nil, err
	}
	if v, ok := r.writes[key]; ok {
		return decodeJSON(r.thread, v)
	}
	res, err := r.callHost(func(_ context.Context, h Host) hostResult {
		v, _ := h.Load(key)
		return hostResult{raw: v}
	})
	if err != nil {
		return nil, err
	}
	return decodeJSON(r.thread, res.raw)
}

// toolsValue is the predeclared tools: tools.NAME and getattr(tools, name)
// give a function that calls the tool NAME.
type toolsValue struct {
	r     *run
	names []string
}

var _ starlark.HasAttrs = (*toolsValue)(nil)

func (t *toolsValue) String() string        { return "<tools>" }
func (t *toolsValue) Type() string          { return "tools" }
func (t *toolsValue) Freeze()               {}
func (t *toolsValue) Truth() starlark.Bool  { return starlark.True }
func (t *toolsValue) Hash() (uint32, error) { return 0, errors.New("unhashable type: tools") }
func (t *toolsValue) AttrNames() []string   { return t.names }

func (t *toolsValue) Attr(name string) (starlark.Value, error) {
	return starlark.NewBuiltin("tools."+name, func(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		return t.r.callTool(name, args, kwargs)
	}), nil
}

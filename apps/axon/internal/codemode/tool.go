package codemode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"sort"
	"strings"
	"sync"

	"github.com/cheetahbyte/axon/internal/core"
	sessionlog "github.com/cheetahbyte/axon/internal/session"
)

// Remote is the set of tools of other providers (MCP servers) that scripts can reach.
//
// Names lists the callable names known without a new connection. Search,
// Describe and Namespace connect the servers they need, at most a bounded
// time each: Search reports a server that did not answer with Warn, Describe
// returns it as err.
type Remote interface {
	Names(ctx context.Context) []string
	Search(ctx context.Context, query, server string, limit int) []Match
	Describe(ctx context.Context, name string) (description string, input, output json.RawMessage, ok bool, err error)
	Namespace(ctx context.Context, server string) (lines []string, ok bool)
	Call(ctx context.Context, env core.ToolEnv, name string, args json.RawMessage) core.ToolResult
	HasOutputSchema(name string) bool
	// EnsureCallable prepares name as Call would, without calling it.
	EnsureCallable(ctx context.Context, cwd, name string) error
}

// Match describes a tool found by a search.
type Match struct{ Name, Namespace, Description string }

const builtinNamespace = "builtin"

type tool struct {
	engine   *Engine
	log      *sessionlog.Log
	remote   Remote
	builtins []core.ToolSpec
	spec     core.ToolSpec // built when Declare runs, so that Spec is cheap
	// client reports the names of the caller's tools, besides the built-in
	// ones, that scripts may call like built-ins; nil: none. See Allow.
	client func(name string) bool
}

// Allow lets scripts of a tool made by NewTool call those tools of the
// caller's agent for which client reports true, through the agent like a
// built-in tool. Call it before the tool is used.
func Allow(t core.Tool, client func(name string) bool) {
	if c, ok := t.(*tool); ok {
		c.client = client
		c.spec = c.buildSpec()
	}
}

// local reports whether name is called through the caller's agent.
func (t *tool) local(name string) bool {
	return builtinCallable[name] || t.client != nil && t.client(name)
}

// NewTool returns the codemode tool. remote may be nil. Declare gives it the
// built-in tools its description lists.
func NewTool(e *Engine, log *sessionlog.Log, remote Remote) core.Tool {
	t := &tool{engine: e, log: log, remote: remote}
	t.spec = t.buildSpec()
	return t
}

// Declare tells a tool made by NewTool which tools of the session scripts can
// call, for its description. Call it before the tool is used.
func Declare(t core.Tool, specs []core.ToolSpec) {
	c, ok := t.(*tool)
	if !ok {
		return
	}
	c.builtins = nil
	for _, s := range specs {
		if builtinCallable[s.Name] {
			c.builtins = append(c.builtins, s)
		}
	}
	sort.Slice(c.builtins, func(i, j int) bool { return c.builtins[i].Name < c.builtins[j].Name })
	c.spec = c.buildSpec()
}

const description = `Use Starlark (Python-like) to batch or chain tool calls and filter large results instead of making separate calls.

No implicit output or top-level return. text(x) emits strings directly, otherwise JSON. image(x) accepts tool images or data:image/...;base64 URLs. print(...) lines follow these items. exit() keeps output. store(key, value) saves session JSON (256000 characters/value, 1000000 total); load_value(key) returns it or None.

tools.<name>({...}) takes one argument dict. Returns text, {"type":"image","mime":...,"data":...}, {"text":...,"images":[...]}, or structured MCP output for tools with output schemas. Errors are values: check hasattr(r, "error"); use fail(r.error) to abort. parallel([{"tool":"grep","args":{...}}, ...]) runs up to 16 concurrently, preserving result order and same-file write order.

ALL_TOOLS lists built-ins and known/cached MCP tools. search_tools(query, limit=10, namespace=None) connects as needed, lists name/namespace/description and warns on servers silent for 10s. describe_tool(name) returns name, description, input_schema and output_schema (JSON Schema). describe_namespace(name) lists a server's tools. Call tools.mcp__<server>__<tool> directly or use getattr(tools, name).

Use raw strings for regexes and shell backslashes (r"\d+\."), True/False and for x in y:. Supports while, recursion, top-level if/for, global reassignment, json (encode/decode/dumps/loads) and re (search/findall/sub/split). No imports, classes, try/except, raise, async or global statements. Use tools for files, network, environment and clock. Limit: 10000000 steps.

Optional first line # @options: {"max_output_tokens": N, "timeout_ms": N} (100–100000 tokens, default 10000; timeout ≥100 ms, default none). Truncation keeps both ends and saves full text to a file.`

func (t *tool) Spec() core.ToolSpec { return t.spec }

func (t *tool) buildSpec() core.ToolSpec {
	var b strings.Builder
	b.WriteString(description)
	names := make([]string, len(t.builtins))
	for i, s := range t.builtins {
		names[i] = Ident(s.Name)
	}
	if len(names) > 0 {
		b.WriteString("\n\nBuilt-in tools callable from scripts: " + strings.Join(names, ", ") + ".")
	}
	if t.client != nil {
		b.WriteString("\n\nThe tools offered to you, other than codemode and context_recall, are callable from scripts too.")
	}
	return core.ToolSpec{
		Name:        "codemode",
		Description: b.String(),
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "code": {"type": "string", "description": "Starlark source."}
  },
  "required": ["code"]
}`),
	}
}

func firstSentence(desc string) string {
	desc = strings.Join(strings.Fields(desc), " ")
	for i := 0; i < len(desc); i++ {
		if desc[i] == '.' && (i+1 == len(desc) || desc[i+1] == ' ') {
			return desc[:i+1]
		}
	}
	return desc
}

func (t *tool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var a struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	opts, err := ParseOptions(a.Code)
	if err != nil {
		opts.MaxOutputTokens = defaultMaxOutputTokens
	}
	var out Output
	var stored map[string]json.RawMessage
	if err != nil {
		out = Output{Err: err.Error(), Kind: "script"}
	} else {
		out, stored = t.engine.Run(ctx, a.Code, opts, &host{t: t, env: env})
	}
	if ctx.Err() != nil || out.Kind == "aborted" {
		return core.ErrorResult(sessionlog.AbortedText)
	}
	if len(stored) > 0 {
		if err := t.log.Store(ctx, stored); err != nil {
			if ctx.Err() != nil {
				return core.ErrorResult(sessionlog.AbortedText)
			}
			out.Err, out.Kind = "store commit: "+err.Error(), "script"
		}
	}
	text, full, cut := Render(out, opts.MaxOutputTokens)
	var blocks []core.Block
	if cut && env.Blobs != nil {
		if name, err := env.Blobs.Put([]byte(full), "txt"); err == nil {
			text += "\nFull output is in the file " + env.Blobs.Path(name)
		}
	}
	blocks = append(blocks, core.Block{Type: core.BlockText, Text: text})
	for _, it := range out.Items {
		if len(it.Image) == 0 || env.Blobs == nil {
			continue
		}
		ext := ".img"
		if exts, _ := mime.ExtensionsByType(it.Mime); len(exts) > 0 {
			ext = exts[0]
		}
		name, err := env.Blobs.Put(it.Image, ext)
		if err != nil {
			blocks[0].Text += "\n[image not stored: " + err.Error() + "]"
			continue
		}
		blocks = append(blocks, core.Block{Type: core.BlockImage, MIME: it.Mime, Blob: name})
	}
	res := core.ToolResult{Blocks: blocks, IsError: out.Err != ""}
	if out.Err != "" {
		res.Detail = "Script error (" + out.Kind + "): " + out.Err
	}
	return res
}

// host is what one script reaches.
type host struct {
	t   *tool
	env core.ToolEnv
}

var _ Host = (*host)(nil)
var _ StoreSizer = (*host)(nil)

func (h *host) specs() []core.ToolSpec {
	if h.env.Nested == nil {
		return nil
	}
	var out []core.ToolSpec
	for _, s := range h.env.Nested.Specs() {
		if h.t.local(s.Name) {
			out = append(out, s)
		}
	}
	return out
}

func (h *host) Tools() []string {
	var names []string
	for _, s := range h.specs() {
		names = append(names, Ident(s.Name))
	}
	if h.t.remote != nil {
		names = append(names, h.t.remote.Names(context.Background())...)
	}
	return names
}

func (h *host) Call(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if err := h.reachable(name); err != nil {
		return nil, err
	}
	if h.env.Nested != nil && !h.t.local(name) {
		// Through the agent, as in a batch, so that the session log records
		// the call before it runs.
		r := h.Batch(ctx, []core.NestedCall{{Name: name, Args: args}})[0]
		return r.Value, r.Err
	}
	var r core.ToolResult
	if h.t.local(name) {
		r = h.env.Nested.Call(ctx, name, args)
	} else {
		r = h.t.remote.Call(ctx, h.env, name, args)
	}
	return h.value(r, name)
}

// reachable checks that a script may call name: a built-in tool of the
// caller's agent, or an MCP tool when there are MCP servers.
func (h *host) reachable(name string) error {
	unavailable := fmt.Errorf("tool %s is not available in scripts", name)
	switch {
	case !Callable(name) && !h.t.local(name):
		return unavailable
	case h.t.local(name):
		for _, s := range h.specs() {
			if s.Name == name {
				return nil
			}
		}
		return unavailable
	case h.t.remote == nil:
		return fmt.Errorf("tool %s not found", name)
	}
	return nil
}

// Batch prepares the MCP tools of calls, at most maxConcurrentCalls at once,
// and runs every call that may run as one batch of the agent.
func (h *host) Batch(ctx context.Context, calls []core.NestedCall) []CallResult { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	out := make([]CallResult, len(calls))
	if h.env.Nested == nil {
		for i, c := range calls {
			out[i].Value, out[i].Err = h.Call(ctx, c.Name, c.Args)
		}
		return out
	}
	slots := make(chan struct{}, maxConcurrentCalls)
	var wg sync.WaitGroup
	aborted := errors.New(sessionlog.AbortedText)
	for i, c := range calls {
		if out[i].Err = h.reachable(c.Name); out[i].Err != nil || h.t.local(c.Name) {
			continue
		}
		if ctx.Err() == nil {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
			}
		}
		// select may take a free slot although ctx is already done.
		if ctx.Err() != nil {
			out[i].Err = aborted
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			out[i].Err = h.t.remote.EnsureCallable(ctx, h.env.Cwd, c.Name)
		}()
	}
	wg.Wait()
	var (
		ready []core.NestedCall
		at    []int
	)
	for i, c := range calls {
		if ctx.Err() != nil && out[i].Err == nil {
			out[i].Err = aborted
		}
		if out[i].Err == nil {
			ready = append(ready, c)
			at = append(at, i)
		}
	}
	if len(ready) == 0 {
		return out
	}
	for j, r := range h.env.Nested.CallBatch(ctx, ready, maxConcurrentCalls) {
		i := at[j]
		out[i].Value, out[i].Err = h.value(r, calls[i].Name)
	}
	return out
}

// value converts a tool result into what the script sees (S3).
func (h *host) value(r core.ToolResult, name string) (json.RawMessage, error) {
	var texts []string
	var images []map[string]string
	var structured json.RawMessage
	for _, b := range r.Blocks {
		switch b.Type {
		case core.BlockText:
			texts = append(texts, b.Text)
			if structured == nil && len(b.Opaque) > 0 {
				structured = b.Opaque
			}
		case core.BlockImage:
			if h.env.Blobs == nil {
				return nil, fmt.Errorf("cannot read image: no blob store")
			}
			data, err := h.env.Blobs.Get(b.Blob)
			if err != nil {
				return nil, fmt.Errorf("cannot read image: %v", err)
			}
			images = append(images, map[string]string{"type": "image", "mime": b.MIME, "data": base64.StdEncoding.EncodeToString(data)})
		case core.BlockThinking, core.BlockToolCall:
			// Thinking and tool-call blocks carry no output for the model.
		}
	}
	text := strings.Join(texts, "\n")
	if r.IsError {
		return nil, fmt.Errorf("%s", text)
	}
	switch {
	case structured != nil && h.t.remote != nil && h.t.remote.HasOutputSchema(name):
		return structured, nil
	case len(images) == 1 && len(texts) == 0:
		return json.Marshal(images[0])
	case len(images) > 0:
		return json.Marshal(map[string]any{"text": text, "images": images})
	}
	return json.Marshal(text)
}

func (h *host) Search(ctx context.Context, query, namespace string, limit int) (json.RawMessage, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	type match struct {
		Name        string `json:"name"`
		Namespace   string `json:"namespace"`
		Description string `json:"description"`
	}
	matches := []match{}
	q := strings.ToLower(strings.TrimSpace(query))
	if namespace == "" || namespace == builtinNamespace {
		var scored []struct {
			m     match
			score int
		}
		for _, s := range h.specs() {
			score := 1
			if q != "" {
				score = 0
				if strings.Contains(strings.ToLower(s.Name), q) {
					score += 2
				}
				if strings.Contains(strings.ToLower(s.Description), q) {
					score++
				}
			}
			if score > 0 {
				scored = append(scored, struct {
					m     match
					score int
				}{match{Ident(s.Name), builtinNamespace, firstSentence(s.Description)}, score})
			}
		}
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
		for _, s := range scored {
			matches = append(matches, s.m)
		}
	}
	if h.t.remote != nil && namespace != builtinNamespace {
		for _, m := range h.t.remote.Search(ctx, query, namespace, limit) {
			matches = append(matches, match(Match{m.Name, m.Namespace, m.Description}))
		}
	}
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return json.Marshal(matches)
}

// toolDescription is what describe_tool returns; a missing schema is null.
type toolDescription struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema"`
}

func (h *host) Describe(ctx context.Context, name string) (json.RawMessage, error) {
	for _, s := range h.specs() {
		if Ident(s.Name) == name {
			return json.Marshal(toolDescription{Name: name, Description: s.Description, InputSchema: s.Schema})
		}
	}
	if h.t.remote != nil {
		desc, in, out, ok, err := h.t.remote.Describe(ctx, name)
		if err != nil {
			return nil, err
		}
		if ok {
			return json.Marshal(toolDescription{Name: name, Description: desc, InputSchema: in, OutputSchema: out})
		}
	}
	return nil, fmt.Errorf("tool %s not found", name)
}

func (h *host) DescribeNamespace(ctx context.Context, name string) (string, error) {
	if name == builtinNamespace {
		var lines []string
		for _, s := range h.specs() {
			lines = append(lines, Ident(s.Name)+": "+firstSentence(s.Description))
		}
		return strings.Join(lines, "\n"), nil
	}
	if h.t.remote != nil {
		if lines, ok := h.t.remote.Namespace(ctx, name); ok {
			return strings.Join(lines, "\n"), nil
		}
	}
	return "", fmt.Errorf("unknown namespace %q", name)
}

func (h *host) Load(key string) (json.RawMessage, bool) { return h.t.log.Stored(key) }

func (h *host) StoredSize() int { return h.t.log.StoredSize() }

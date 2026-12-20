package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Limits of one RunWithTools, RunWithWrites or RunNative run.
const (
	maxRequests      = 8  // logical model requests
	maxCalls         = 16 // tool calls in total
	maxCallsPerReply = 4  // tool calls in one reply
	maxResultBytes   = 64 << 10
	maxCallIDBytes   = 256
)

var truncationMarker = fmt.Sprintf("\n[truncated: the result exceeded %d bytes]", maxResultBytes)

// toolset is the fixed set of tools one run offers. Calls to any other name
// are rejected without reaching the handler.
type toolset struct {
	specs []soma.ToolSpec
	names string // for the model, e.g. "list and read"
}

func (s toolset) offers(name string) bool {
	for _, t := range s.specs {
		if t.Name == name {
			return true
		}
	}
	return false
}

// field describes one tool argument. Strings may be required to be
// non-empty; numbers are integers of at least min and, when max is set, at
// most max.
type field struct {
	name     string
	number   bool
	min, max int64
	required bool
	nonEmpty bool
	desc     string
}

var (
	pathField     = field{name: "path", required: true, nonEmpty: true, desc: `Path relative to the workspace root; use "." for the root.`}
	revisionField = field{name: "revision", nonEmpty: true, desc: "The file revision returned by the latest read or change of this file."}
)

// toolFields lists each tool's arguments in canonical order.
var toolFields = map[string][]field{
	"list": {pathField, {name: "offset", number: true, desc: "Zero-based index of the first entry to return."}},
	"read": {pathField, {name: "offset", number: true, desc: "Zero-based byte offset to start reading from."}},
	"write": {pathField,
		{name: "content", required: true, desc: "The complete new UTF-8 text of the file."},
		withDesc(revisionField, "Omit to create a file that must not exist yet. To replace a file, pass the revision returned by the latest read or change of it.")},
	"edit": {pathField,
		{name: "old", required: true, nonEmpty: true, desc: "Exact text to replace; it must occur exactly once in the file."},
		{name: "new", required: true, desc: "Replacement text."},
		{name: "revision", required: true, nonEmpty: true, desc: revisionField.desc}},
	"shell": {
		{name: "command", required: true, nonEmpty: true, desc: "The command line, run by /bin/sh -c."},
		{name: "cwd", nonEmpty: true, desc: "Working directory relative to the workspace root; defaults to the root."},
		{name: "timeout_seconds", number: true, min: 1, max: 120, desc: "Seconds before the command is stopped; defaults to 30."}},
}

// mutationResult is what the handler must return for a successful write or
// edit: {"path": the changed path, "revision": its new revision}.
var mutationResult = []field{{name: "path", required: true, nonEmpty: true}, {name: "revision", required: true, nonEmpty: true}}

func withDesc(f field, desc string) field { f.desc = desc; return f }

func spec(name, description string) soma.ToolSpec {
	props := map[string]any{}
	required := []string{}
	for _, f := range toolFields[name] {
		p := map[string]any{"type": "string", "description": f.desc}
		if f.number {
			p = map[string]any{"type": "integer", "minimum": f.min, "description": f.desc}
			if f.max > 0 {
				p["maximum"] = f.max
			}
		} else if f.nonEmpty {
			p["minLength"] = 1
		}
		props[f.name] = p
		if f.required {
			required = append(required, f.name)
		}
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false})
	return soma.ToolSpec{Name: name, Description: description, Schema: b}
}

var (
	listSpec  = spec("list", "List the entries of a directory in the workspace. Results are paged; to continue, call again with offset set to the next entry index.")
	readSpec  = spec("read", "Read a UTF-8 text file in the workspace. Results are paged; to continue, call again with offset set to the next byte offset.")
	writeSpec = spec("write", "Create or replace a UTF-8 text file in the workspace. Without revision the file is created and must not exist; with revision it is replaced only if unchanged since that revision. Returns the path and new revision.")
	editSpec  = spec("edit", "Replace one exact, unique occurrence of old with new in a UTF-8 text file in the workspace, only if the file is unchanged since revision. Returns the path and new revision.")
	shellSpec = spec("shell", "Run a foreground command as the OS user with closed stdin and a clean environment. This is not a sandbox: the command can reach anything the user can, regardless of cwd. Returns status (exited, timeout, cancelled or launch_failed), exit_code when exited, bounded stdout and stderr, and whether output was truncated.")

	readTools   = toolset{specs: []soma.ToolSpec{listSpec, readSpec}, names: "list and read"}
	writeTools  = toolset{specs: []soma.ToolSpec{listSpec, readSpec, writeSpec, editSpec}, names: "list, read, write and edit"}
	nativeTools = toolset{specs: []soma.ToolSpec{listSpec, readSpec, writeSpec, editSpec, shellSpec}, names: "list, read, write, edit and shell"}
)

func isMutation(name string) bool { return name == "write" || name == "edit" }

// toolHandler performs one validated tool call. See RunWithTools.
type toolHandler = func(context.Context, string, json.RawMessage) (string, error)

// RunWithTools runs prompt like Run, but offers the model the read-only list
// and read tools and loops until a reply asks for none. Each valid call from
// a completed reply is passed to call, serially and in reply order, with
// canonical JSON arguments {"path": string, "offset"?: non-negative integer}.
// The returned string, or the error text, is sent to the model only; it is
// capped and never appears in events or results. Unknown tools and invalid
// arguments are answered with an error without calling call. A malformed
// batch, a truncated reply or an exhausted limit ends the run before any call
// of that reply runs. call must honor ctx.
func RunWithTools(ctx context.Context, cfg Config, prompt string, obs Observer, call func(context.Context, string, json.RawMessage) (string, error)) (Result, error) {
	return runTools(ctx, cfg, prompt, obs, call, readTools)
}

// RunWithWrites is RunWithTools that also offers write and edit; only it
// dispatches them. Their canonical arguments are
//
//	write: {"path": string, "content": string, "revision"?: non-empty string}
//	edit:  {"path": string, "old": non-empty string, "new": string, "revision": non-empty string}
//
// A successful write or edit must return {"path": string, "revision":
// non-empty string}, where path is the requested path, cleaned and relative
// to the workspace. Its ToolFinished event then carries ChangedPath. Any
// other success result is reported to the model as an error saying the file
// may have changed. Mutations are never retried; an error returned after
// cancellation reports the call as cancelled, its effect unknown.
func RunWithWrites(ctx context.Context, cfg Config, prompt string, obs Observer, call func(context.Context, string, json.RawMessage) (string, error)) (Result, error) {
	return runTools(ctx, cfg, prompt, obs, call, writeTools)
}

// RunNative is RunWithWrites that also offers shell; only it dispatches
// shell, so calling it is the explicit grant of unrestricted native execution
// as the OS user. It is not a sandbox. Canonical shell arguments are
//
//	shell: {"command": non-empty string, "cwd"?: non-empty string, "timeout_seconds"?: integer 1..120}
//
// A shell call must return {"status": "exited"|"timeout"|"cancelled"|
// "launch_failed", "exit_code": integer (only when exited), "stdout":
// string, "stderr": string, "truncated": bool}. Its ToolFinished event then
// carries ShellStatus, ExitCode and Truncated, and the model sees the result
// re-encoded. An exit, zero or not, is ToolOK; timeout and launch_failed are
// ToolError; cancelled is ToolCancelled. Any other success result is reported
// to the model as an error saying the command may have run.
func RunNative(ctx context.Context, cfg Config, prompt string, obs Observer, call func(context.Context, string, json.RawMessage) (string, error)) (Result, error) {
	return runTools(ctx, cfg, prompt, obs, call, nativeTools)
}

func runTools(ctx context.Context, cfg Config, prompt string, obs Observer, call toolHandler, tools toolset) (Result, error) {
	if err := validate(ctx, cfg, prompt); err != nil {
		return Result{}, err
	}
	if call == nil {
		return Result{}, &InputError{Field: "tools", Message: "no tool handler is configured"}
	}
	p, err := newProvider(cfg)
	if err != nil {
		return Result{}, err
	}

	r := &run{obs: obs}
	r.res.RunInfo = RunInfo{RunID: newID(), RequestID: newID(), Initiator: InitiatorUser, Upstream: cfg.Upstream, Model: cfg.Model}
	r.emit(Event{Kind: EventStarted, Run: r.res.RunInfo})
	r.start = time.Now()
	stopWatch := context.AfterFunc(ctx, func() { r.setState(StateStopping) })
	defer stopWatch()

	messages := []soma.Message{userMessage(prompt)}
	for {
		reqID := r.res.RequestID
		if r.res.Requests > 0 {
			reqID = newID()
		}
		if !r.beginRequest(ctx, reqID) {
			return r.stopped(ctx), nil
		}
		msg, err := r.stream(ctx, p, soma.Request{Model: cfg.Model, Messages: messages, Tools: tools.specs})

		r.mu.Lock()
		if ctx.Err() != nil || err != nil || msg.StopReason == soma.StopLength || (msg.StopReason != soma.StopToolCalls && !hasCalls(msg)) {
			r.complete(ctx, msg, err)
			return r.end(), nil
		}
		r.settleReply(msg)
		calls, problem := parseBatch(msg, tools)
		switch {
		case problem != "":
			r.fail(FailToolCall, 0, problem)
		case len(calls) > maxCallsPerReply:
			r.fail(FailLimit, 0, fmt.Sprintf("the model asked for %d tool calls in one reply; at most %d are allowed", len(calls), maxCallsPerReply))
		case r.res.Requests >= maxRequests:
			r.fail(FailLimit, 0, fmt.Sprintf("the model did not finish within %d requests", maxRequests))
		case r.res.ToolCalls+len(calls) > maxCalls:
			r.fail(FailLimit, 0, fmt.Sprintf("the model asked for more than %d tool calls in total", maxCalls))
		}
		if r.res.Outcome != "" {
			r.res.Text = r.prior
			r.res.Partial = r.res.Text != ""
			return r.end(), nil
		}
		r.mu.Unlock()

		results, ok := r.dispatch(ctx, reqID, calls, call)
		if !ok {
			return r.stopped(ctx), nil
		}
		messages = append(messages, msg)
		messages = append(messages, results...)
	}
}

// beginRequest admits the next request unless the run is stopping.
func (r *run) beginRequest(ctx context.Context, reqID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil || r.closed || r.state == StateStopping {
		return false
	}
	r.res.Requests++
	r.emit(Event{Kind: EventRequest, Request: RequestInfo{RequestID: reqID, Number: r.res.Requests}})
	r.state = StateRequesting
	r.emit(Event{Kind: EventState, State: StateRequesting})
	return true
}

// settleReply records a completed tool-use reply: its text becomes visible
// (sending any unstreamed suffix) and its usage is counted. r.mu is held.
func (r *run) settleReply(msg soma.Message) {
	text := r.streamed.String()
	if final := msg.Text(); len(final) > len(text) && strings.HasPrefix(final, text) {
		if r.state != StateStopping {
			if r.res.TimeToFirstText == nil {
				ttft := time.Since(r.start)
				r.res.TimeToFirstText = &ttft
			}
			r.emit(Event{Kind: EventText, Text: final[len(text):]})
		}
		text = final
	}
	r.prior += text
	r.streamed.Reset()
	r.addUsage(msg.Usage)
	r.res.Upstream = UpstreamReported
	r.res.FinishReason = string(msg.StopReason)
}

// stopped ends a run whose context ended between requests or during a tool.
func (r *run) stopped(ctx context.Context) Result {
	r.mu.Lock()
	r.res.Text = r.prior
	if r.res.Upstream == "" {
		r.res.Upstream = UpstreamNotDispatched
	}
	r.finishContext(ctx.Err())
	r.res.Partial = r.res.Text != ""
	return r.end()
}

// end closes the run and returns its result. r.mu is held and released.
func (r *run) end() Result {
	defer r.mu.Unlock()
	r.closed = true
	r.res.Elapsed = time.Since(r.start)
	return r.res
}

type toolCall struct {
	id, name string
	offered  bool            // the run offers the tool
	args     json.RawMessage // canonical, when valid
	reject   string          // model-visible reason the call was not dispatched
}

func hasCalls(msg soma.Message) bool {
	for _, b := range msg.Blocks {
		if b.Type == soma.BlockToolCall {
			return true
		}
	}
	return false
}

// parseBatch validates a completed reply's tool calls. A non-empty problem
// is a safe reason to dispatch none of them.
func parseBatch(msg soma.Message, tools toolset) (calls []toolCall, problem string) {
	if msg.StopReason != soma.StopToolCalls {
		return nil, "the model returned tool calls in a reply that did not end for tool use"
	}
	seen := map[string]bool{}
	for _, b := range msg.Blocks {
		if b.Type != soma.BlockToolCall {
			continue
		}
		if b.CallID == "" || len(b.CallID) > maxCallIDBytes || strings.IndexFunc(b.CallID, unicode.IsControl) >= 0 || seen[b.CallID] {
			return nil, "the model returned a tool call batch with missing, malformed or duplicate call IDs"
		}
		seen[b.CallID] = true
		c := toolCall{id: b.CallID, name: b.Name, offered: tools.offers(b.Name)}
		if c.offered {
			var reason string
			if c.args, reason = canonicalArgs(b.Name, b.Args); reason != "" {
				c.reject = "invalid arguments: " + reason
			}
		} else {
			c.reject = "unknown tool; the available tools are " + tools.names
		}
		calls = append(calls, c)
	}
	if len(calls) == 0 {
		return nil, "the model ended its reply for tool use without a tool call"
	}
	return calls, ""
}

// canonicalArgs strictly validates the arguments of the offered tool name
// and re-encodes them in canonical field order, so the handler never sees
// duplicate keys, extra or null fields, or odd numbers.
func canonicalArgs(name string, raw json.RawMessage) (json.RawMessage, string) {
	fields := toolFields[name]
	vals, reason := parseObject(raw, fields)
	if reason != "" {
		return nil, reason
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for _, f := range fields {
		v, ok := vals[f.name]
		if !ok {
			continue
		}
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.name)
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), ""
}

// parseObject decodes one JSON object holding only the given fields, each
// at most once and of its type, with every required field present. Values
// are returned re-encoded.
func parseObject(raw json.RawMessage, fields []field) (map[string]json.RawMessage, string) {
	var names []string
	for _, f := range fields {
		names = append(names, strconv.Quote(f.name))
	}
	allowed := strings.Join(names, ", ")
	notObject := "arguments must be one JSON object with only the fields " + allowed
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, notObject
	}
	vals := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		key, _ := tok.(string)
		if _, dup := vals[key]; err != nil || dup {
			return nil, "arguments must not repeat a field"
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, notObject
		}
		f, ok := lookupField(fields, key)
		if !ok {
			return nil, "only the fields " + allowed + " are allowed"
		}
		canon, reason := checkValue(f, v)
		if reason != "" {
			return nil, reason
		}
		vals[key] = canon
	}
	if _, err := dec.Token(); err != nil {
		return nil, notObject
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, notObject
	}
	for _, f := range fields {
		if _, ok := vals[f.name]; f.required && !ok {
			if f.name == "path" {
				return nil, `"path" is required; use "." for the workspace root`
			}
			return nil, strconv.Quote(f.name) + " is required"
		}
	}
	return vals, ""
}

func lookupField(fields []field, name string) (field, bool) {
	for _, f := range fields {
		if f.name == name {
			return f, true
		}
	}
	return field{}, false
}

func checkValue(f field, v json.RawMessage) (json.RawMessage, string) {
	q := strconv.Quote(f.name)
	if f.number {
		n, err := strconv.ParseInt(string(v), 10, 64)
		if f.max > 0 && (err != nil || n < f.min || n > f.max) {
			return nil, fmt.Sprintf("%s must be an integer from %d to %d", q, f.min, f.max)
		}
		if err != nil || n < f.min {
			return nil, q + " must be a non-negative integer"
		}
		return strconv.AppendInt(nil, n, 10), ""
	}
	var s string
	if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil {
		return nil, q + " must be a string"
	}
	if f.nonEmpty && s == "" {
		if f.name == "path" {
			return nil, `"path" is required; use "." for the workspace root`
		}
		return nil, q + " must not be empty"
	}
	b, _ := json.Marshal(s)
	return b, ""
}

// changedPath validates a successful mutation result for the requested
// path. It returns the canonical result and the changed path, or ok false.
func changedPath(result string, args json.RawMessage) (canon, changed string, ok bool) {
	var req struct{ Path string }
	if json.Unmarshal(args, &req) != nil {
		return "", "", false
	}
	vals, reason := parseObject(json.RawMessage(result), mutationResult)
	if reason != "" {
		return "", "", false
	}
	var p string
	_ = json.Unmarshal(vals["path"], &p)
	if p != path.Clean(req.Path) || p == "." || !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", "", false
	}
	return `{"path":` + string(vals["path"]) + `,"revision":` + string(vals["revision"]) + `}`, p, true
}

// shellReport is the result a shell handler must return.
type shellReport struct {
	Status    string  `json:"status"`
	ExitCode  *int    `json:"exit_code,omitempty"`
	Stdout    *string `json:"stdout"`
	Stderr    *string `json:"stderr"`
	Truncated *bool   `json:"truncated"`
}

// parseShellResult strictly validates a shell handler result and returns it
// with its canonical encoding, or ok false.
func parseShellResult(result string) (sr shellReport, canon string, ok bool) {
	dec := json.NewDecoder(strings.NewReader(result))
	dec.DisallowUnknownFields()
	if dec.Decode(&sr) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return sr, "", false
	}
	switch {
	case sr.Stdout == nil || sr.Stderr == nil || sr.Truncated == nil:
		return sr, "", false
	case sr.Status == "exited":
		if sr.ExitCode == nil {
			return sr, "", false
		}
	case sr.Status == "timeout", sr.Status == "cancelled", sr.Status == "launch_failed":
		if sr.ExitCode != nil {
			return sr, "", false
		}
	default:
		return sr, "", false
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(sr)
	return sr, strings.TrimSuffix(b.String(), "\n"), true
}

// dispatch runs a validated batch serially. It returns false when the run's
// context ended; no later call starts then.
func (r *run) dispatch(ctx context.Context, reqID string, calls []toolCall, call toolHandler) ([]soma.Message, bool) {
	out := make([]soma.Message, 0, len(calls))
	for _, c := range calls {
		if ctx.Err() != nil {
			return nil, false
		}
		info := ToolInfo{OperationID: newID(), RequestID: reqID, Name: "unknown", Phase: ToolStarted}
		if c.offered {
			info.Name = c.name
		}
		r.toolEvent(info)
		begin := time.Now()

		text, isErr, outcome := c.reject, true, ToolRejected
		if c.reject == "" {
			res, err := call(ctx, c.name, c.args)
			text, isErr, outcome = interpretResult(ctx, c, res, err, &info)
		}
		info.Phase, info.Outcome, info.Elapsed = ToolFinished, outcome, time.Since(begin)
		var capped bool
		text, capped = capResult(text)
		info.Truncated = info.Truncated || capped
		r.toolEvent(info)
		if ctx.Err() != nil {
			return nil, false
		}
		out = append(out, soma.Message{Role: soma.RoleTool, CallID: c.id, ToolName: c.name, IsError: isErr, Blocks: []soma.Block{{Type: soma.BlockText, Text: text}}})
	}
	return out, true
}

// interpretResult turns a dispatched call's handler result into the text the
// model sees, whether it is an error, and the outcome. It records shell and
// changed-path metadata in info.
func interpretResult(ctx context.Context, c toolCall, res string, err error, info *ToolInfo) (string, bool, ToolOutcome) {
	switch {
	case err != nil && ctx.Err() != nil:
		return res, false, ToolCancelled
	case err != nil:
		return err.Error(), true, ToolError
	case c.name == "shell":
		sr, canon, ok := parseShellResult(res)
		if !ok {
			return "the shell tool did not report its result correctly; the command may have run and changed state", true, ToolError
		}
		info.ShellStatus, info.ExitCode, info.Truncated = sr.Status, sr.ExitCode, *sr.Truncated
		switch sr.Status {
		case "timeout", "launch_failed":
			return canon, true, ToolError
		case "cancelled":
			return canon, true, ToolCancelled
		}
		return canon, false, ToolOK
	case isMutation(c.name):
		canon, p, ok := changedPath(res, c.args)
		if !ok {
			return "the " + c.name + " tool did not report its result correctly; the file may have changed, so read it before trying again", true, ToolError
		}
		info.ChangedPath = p
		return canon, false, ToolOK
	}
	return res, false, ToolOK
}

func (r *run) toolEvent(info ToolInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if info.Phase == ToolStarted {
		r.res.ToolCalls++
		if r.state != StateStopping && r.state != StateRunningTool {
			r.state = StateRunningTool
			r.emit(Event{Kind: EventState, State: StateRunningTool})
		}
	}
	r.emit(Event{Kind: EventTool, Tool: info})
}

// capResult bounds text entering model context, cutting on a rune boundary
// and marking the truncation.
func capResult(s string) (string, bool) {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= maxResultBytes {
		return s, false
	}
	cut := maxResultBytes - len(truncationMarker)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncationMarker, true
}

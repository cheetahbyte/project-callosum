package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Limits of one RunWithTools run.
const (
	maxRequests      = 8  // logical model requests
	maxCalls         = 16 // tool calls in total
	maxCallsPerReply = 4  // tool calls in one reply
	maxResultBytes   = 64 << 10
	maxCallIDBytes   = 256
)

var truncationMarker = fmt.Sprintf("\n[truncated: the result exceeded %d bytes]", maxResultBytes)

const pathDescription = `Path relative to the workspace root; use "." for the root.`

var toolSpecs = []soma.ToolSpec{
	{
		Name:        "list",
		Description: "List the entries of a directory in the workspace. Results are paged; to continue, call again with offset set to the next entry index.",
		Schema:      toolSchema("Zero-based index of the first entry to return."),
	},
	{
		Name:        "read",
		Description: "Read a UTF-8 text file in the workspace. Results are paged; to continue, call again with offset set to the next byte offset.",
		Schema:      toolSchema("Zero-based byte offset to start reading from."),
	},
}

func toolSchema(offset string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":   map[string]any{"type": "string", "description": pathDescription},
			"offset": map[string]any{"type": "integer", "minimum": 0, "description": offset},
		},
		"required":             []string{"path"},
		"additionalProperties": false,
	})
	return b
}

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
		msg, err := r.stream(ctx, p, soma.Request{Model: cfg.Model, Messages: messages, Tools: toolSpecs})

		r.mu.Lock()
		if ctx.Err() != nil || err != nil || msg.StopReason == soma.StopLength || (msg.StopReason != soma.StopToolCalls && !hasCalls(msg)) {
			r.complete(ctx, msg, err)
			return r.end(), nil
		}
		r.settleReply(msg)
		calls, problem := parseBatch(msg)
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
func parseBatch(msg soma.Message) (calls []toolCall, problem string) {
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
		c := toolCall{id: b.CallID, name: b.Name}
		if knownTool(b.Name) {
			var reason string
			if c.args, reason = canonicalArgs(b.Args); reason != "" {
				c.reject = "invalid arguments: " + reason
			}
		} else {
			c.reject = "unknown tool; the available tools are list and read"
		}
		calls = append(calls, c)
	}
	if len(calls) == 0 {
		return nil, "the model ended its reply for tool use without a tool call"
	}
	return calls, ""
}

func knownTool(name string) bool { return name == "list" || name == "read" }

// canonicalArgs strictly validates list/read arguments and re-encodes them,
// so the handler never sees duplicate keys, extra fields or odd numbers.
func canonicalArgs(raw json.RawMessage) (json.RawMessage, string) {
	const notObject = `arguments must be one JSON object with a string "path" and an optional "offset"`
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, notObject
	}
	var args struct {
		Path   string `json:"path"`
		Offset *int64 `json:"offset,omitempty"`
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, _ := tok.(string)
		if err != nil || seen[key] {
			return nil, "arguments must not repeat a field"
		}
		seen[key] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, notObject
		}
		switch key {
		case "path":
			if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &args.Path) != nil {
				return nil, `"path" must be a string`
			}
		case "offset":
			n, err := strconv.ParseInt(string(v), 10, 64)
			if err != nil || n < 0 {
				return nil, `"offset" must be a non-negative integer`
			}
			args.Offset = &n
		default:
			return nil, `only "path" and "offset" are allowed`
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, notObject
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, notObject
	}
	if args.Path == "" {
		return nil, `"path" is required; use "." for the workspace root`
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, notObject
	}
	return b, ""
}

// dispatch runs a validated batch serially. It returns false when the run's
// context ended; no later call starts then.
func (r *run) dispatch(ctx context.Context, reqID string, calls []toolCall, call func(context.Context, string, json.RawMessage) (string, error)) ([]soma.Message, bool) {
	out := make([]soma.Message, 0, len(calls))
	for _, c := range calls {
		if ctx.Err() != nil {
			return nil, false
		}
		info := ToolInfo{OperationID: newID(), RequestID: reqID, Name: "unknown", Phase: ToolStarted}
		if knownTool(c.name) {
			info.Name = c.name
		}
		r.toolEvent(info)
		begin := time.Now()

		text, isErr, outcome := c.reject, true, ToolRejected
		if c.reject == "" {
			res, err := call(ctx, c.name, c.args)
			text, isErr, outcome = res, false, ToolOK
			switch {
			case err != nil && ctx.Err() != nil:
				outcome = ToolCancelled
			case err != nil:
				text, isErr, outcome = err.Error(), true, ToolError
			}
		}
		info.Phase, info.Outcome, info.Elapsed = ToolFinished, outcome, time.Since(begin)
		text, info.Truncated = capResult(text)
		r.toolEvent(info)
		if ctx.Err() != nil {
			return nil, false
		}
		out = append(out, soma.Message{Role: soma.RoleTool, CallID: c.id, ToolName: c.name, IsError: isErr, Blocks: []soma.Block{{Type: soma.BlockText, Text: text}}})
	}
	return out, true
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

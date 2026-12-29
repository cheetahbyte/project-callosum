package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The model-facing tools Handle answers.
const (
	ToolList = "mcp_list"
	ToolCall = "mcp_call"
)

// Statuses of a Report.
const (
	// StatusOK: the server answered; for a call, without a tool error.
	StatusOK = "ok"
	// StatusToolError: the server answered a call with an error, which
	// includes the server denying it.
	StatusToolError = "tool_error"
	// StatusRefused: the call was malformed; the server was not asked.
	StatusRefused = "refused"
	// StatusUnavailable: the server could not be started or reached, was
	// stopped earlier, or refused the request unrun.
	StatusUnavailable = "unavailable"
	// StatusUnknown: the request was sent and no answer arrived. A call
	// may have taken effect. The server was stopped.
	StatusUnknown = "unknown"
)

// Bounds on what a server may send and on what reaches the model.
const (
	maxMessageBytes     = 1 << 20  // one JSON-RPC message
	maxStrayMessages    = 256      // messages other than the awaited response, per request
	maxListPages        = 10       // tools/list pages
	maxTools            = 256      // tools kept from discovery
	maxToolNameBytes    = 128      // a tool name kept from discovery
	maxDescriptionBytes = 1024     // one tool description, JSON-encoded
	maxSchemaBytes      = 8 << 10  // one input schema
	listBudget          = 40 << 10 // descriptions and schemas of one mcp_list result
	contentBudget       = 48 << 10 // the JSON-encoded content of one mcp_call result
	maxMessageText      = 1024     // a server error message, JSON-encoded
	closeGrace          = time.Second
)

const protocolVersion = "2025-06-18"

// shownName matches a tool name that diagnostics may show.
var shownName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// supportedVersions are the protocol revisions whose initialize, tools/list
// and tools/call exchanges this client implements.
var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Report is the JSON result of Handle.
type Report struct {
	Status string `json:"status"`
	Server string `json:"server"`
	// Tool is the called tool, set only when the server listed it.
	Tool string `json:"tool,omitempty"`
	// Tools lists the tools the server offers (ToolList), as many as fit.
	Tools []ToolInfo `json:"tools,omitempty"`
	// Omitted counts listed tools left out of Tools to fit.
	Omitted int `json:"omitted,omitempty"`
	// Content is the text of a call's result: untrusted server output.
	Content string `json:"content,omitempty"`
	// Message is Callosum's explanation of a status other than ok.
	Message string `json:"message,omitempty"`
	// Truncated says that server text was cut or omitted to fit.
	Truncated bool `json:"truncated"`
}

// ToolInfo describes one tool, in the server's words.
type ToolInfo struct {
	Name          string          `json:"name"`
	Description   string          `json:"description,omitempty"`
	InputSchema   json.RawMessage `json:"input_schema,omitempty"`
	SchemaOmitted bool            `json:"schema_omitted,omitempty"`
}

// Client talks to the server of one Definition. It is safe for concurrent
// use; calls are serialized.
type Client struct {
	def Definition

	mu      sync.Mutex
	started bool   // a launch was attempted; there is never a second one
	down    string // why the server is unavailable; "" while it may be used
	renewed bool   // an ended HTTP session was already replaced once
	conn    conn
	nextID  int64
	tools   []ToolInfo // tools the server offers
	partial bool       // discovery stopped at maxListPages or maxTools
}

// conn carries JSON-RPC messages to one server.
type conn interface {
	// exchange sends a request. next yields the server's messages until done.
	exchange(ctx context.Context, msg []byte) (next func() ([]byte, error), done func(), err error)
	notify(ctx context.Context, msg []byte) error
	reply(ctx context.Context, msg []byte) error
	negotiated(version string)
	close(grace bool)
}

// notRunError is a failure after which the server certainly did not run the
// request. Its reason completes "it ...".
type notRunError struct {
	reason       string
	sessionEnded bool
}

func (e *notRunError) Error() string { return e.reason }

// New returns a client for def. Nothing is started until Handle needs the
// server.
func New(def Definition) *Client { return &Client{def: def} }

// Handle answers a model-facing ToolList or ToolCall call with a JSON
// Report. ToolCall takes {"tool": string, "arguments"?: object}. The
// server is launched or contacted on the first call that needs it. A request that gets
// no answer before the definition's timeout or the end of ctx stops the
// server for good: later calls report StatusUnavailable, and nothing is
// ever sent twice. The error is non-nil only for another tool name.
func (c *Client) Handle(ctx context.Context, name string, args json.RawMessage) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var r Report
	switch name {
	case ToolList:
		r = c.list(ctx)
	case ToolCall:
		var a struct {
			Tool      string          `json:"tool"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(args, &a) != nil {
			r = Report{Status: StatusRefused, Message: `the arguments must be {"tool": string, "arguments"?: object}`}
		} else {
			r = c.call(ctx, a.Tool, a.Arguments)
		}
	default:
		return "", errors.New("mcp: not an MCP tool")
	}
	r.Server = c.def.Name
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(r)
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// Close stops the server, if it runs, and removes its temporary directory.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop("the MCP client is closed", c.down == "")
}

func (c *Client) list(ctx context.Context) Report {
	if reason := c.ensure(ctx); reason != "" {
		return Report{Status: StatusUnavailable, Message: reason}
	}
	r := Report{Status: StatusOK, Truncated: c.partial}
	budget := listBudget
	for i, t := range c.tools {
		if budget -= len(t.Name) + len(t.Description) + 64; budget < 0 {
			r.Omitted, r.Truncated = len(c.tools)-i, true
			break
		}
		info := ToolInfo{Name: t.Name, Description: t.Description}
		if t.SchemaOmitted || len(t.InputSchema) > budget {
			info.SchemaOmitted, r.Truncated = true, true
		} else {
			info.InputSchema = t.InputSchema
			budget -= len(t.InputSchema)
		}
		r.Tools = append(r.Tools, info)
	}
	if c.partial {
		r.Message = fmt.Sprintf("the server's tool list did not end within %d pages or %d tools; later tools are not shown", maxListPages, maxTools)
	}
	return r
}

func (c *Client) call(ctx context.Context, tool string, args json.RawMessage) Report {
	if tool == "" {
		return Report{Status: StatusRefused, Message: `"tool" must name a tool of the server; nothing was sent`}
	}
	var r Report
	if reason := c.ensure(ctx); reason != "" {
		r.Status, r.Message = StatusUnavailable, reason
		return r
	}
	// The server decides whether the call may run, also for a tool it did
	// not list. Only a listed, plain name is reported, since it is shown.
	if c.offers(tool) && shownName.MatchString(tool) {
		r.Tool = tool
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	cctx, cancel := context.WithTimeout(ctx, c.def.CallTimeout)
	defer cancel()
	res, rpcErr, err := c.request(cctx, "tools/call", map[string]any{"name": tool, "arguments": args})
	var refused *notRunError
	switch {
	case errors.Is(err, errNotSent):
		r.Status, r.Message = StatusUnavailable, "the run stopped before the request was sent"
	case errors.As(err, &refused) && refused.sessionEnded && !c.renewed:
		c.renewed, c.started, c.tools, c.partial = true, false, nil, false
		c.conn.close(false)
		c.conn = nil
		r.Status, r.Message = StatusUnavailable, "the server ended the session; the call was not run. A later request starts a new session."
	case refused != nil:
		c.stop("the MCP server is unavailable: it "+refused.reason+"; it is not started again in this run", false)
		r.Status, r.Message = StatusUnavailable, "the server "+refused.reason+"; the call was not run"
	case err != nil:
		c.stop("the server was stopped after a call whose outcome is unknown; it is not restarted in this run", false)
		r.Status = StatusUnknown
		r.Message = "the server " + err.Error() + ". The call may have taken effect; it was not retried. Do not repeat it without checking. The server was stopped and stays unavailable for this run."
	case rpcErr != nil:
		msg, _ := fit(rpcErr.Message, maxMessageText)
		r.Status, r.Content = StatusToolError, "server error "+strconv.FormatInt(rpcErr.Code, 10)+": "+msg
	default:
		r.Status, r.Content, r.Truncated = toolResult(res)
	}
	return r
}

// toolResult turns a tools/call result into a status and bounded text.
// Content other than text is named, not included.
func toolResult(raw json.RawMessage) (status, content string, truncated bool) {
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError    bool            `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return StatusToolError, "the server answered, but not with a valid MCP tool result", false
	}
	var parts []string
	for _, b := range res.Content {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image", "audio", "resource", "resource_link":
			parts = append(parts, "["+b.Type+" content omitted]")
		default:
			parts = append(parts, "[unsupported content omitted]")
		}
	}
	text := strings.Join(parts, "\n")
	if len(parts) == 0 && len(res.Structured) > 0 && string(res.Structured) != "null" {
		text = string(res.Structured)
	}
	status = StatusOK
	if res.IsError {
		status = StatusToolError
	}
	content, truncated = fit(text, contentBudget)
	return status, content, truncated
}

// fit returns s as valid UTF-8 whose JSON encoding takes at most budget
// bytes, and whether it was cut.
func fit(s string, budget int) (string, bool) {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	cut := false
	for {
		b, _ := json.Marshal(s)
		if len(b) <= budget {
			return s, cut
		}
		n := min(len(s)*budget/len(b), len(s)-1)
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s, cut = s[:n], true
	}
}

func (c *Client) offers(tool string) bool {
	return slices.ContainsFunc(c.tools, func(t ToolInfo) bool { return t.Name == tool })
}

// ensure launches the server on first use and returns "" when it can be
// used, or why it cannot. A failed launch is never repeated.
func (c *Client) ensure(ctx context.Context) string {
	if c.down != "" || c.started {
		return c.down
	}
	if ctx.Err() != nil {
		return "the run stopped before the server was started"
	}
	c.started = true
	sctx, cancel := context.WithTimeout(ctx, c.def.StartTimeout)
	defer cancel()
	if err := c.start(sctx); err != nil {
		c.stop("the MCP server is unavailable: "+err.Error()+"; it is not started again in this run", false)
	}
	return c.down
}

// start launches or addresses the server, completes the MCP handshake and
// discovers its tools. Its errors are safe to show.
func (c *Client) start(ctx context.Context) error {
	if c.def.URL != "" {
		c.conn = newHTTPConn(c.def)
	} else {
		server, err := launch(ctx, c.def)
		if err != nil {
			return err
		}
		c.conn = server
	}
	res, rpcErr, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "callosum", "version": "0"},
	})
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	switch {
	case err != nil:
		return handshakeError("during the MCP handshake", err)
	case rpcErr != nil || json.Unmarshal(res, &init) != nil:
		return errors.New("it refused the MCP handshake")
	case !slices.Contains(supportedVersions, init.ProtocolVersion):
		return errors.New("it speaks an MCP protocol version this client does not support")
	}
	c.conn.negotiated(init.ProtocolVersion)
	ready, err := encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if err == nil {
		err = c.conn.notify(ctx, ready)
	}
	if err != nil {
		return handshakeError("during the MCP handshake", err)
	}
	return c.discover(ctx)
}

func handshakeError(during string, err error) error {
	var refused *notRunError
	if errors.As(err, &refused) {
		return errors.New("it " + refused.reason)
	}
	return fmt.Errorf("%s it %w", during, err)
}

// discover reads the server's tool list, keeping at most maxTools.
func (c *Client) discover(ctx context.Context) error {
	cursor := ""
	for page := 0; ; page++ {
		if page == maxListPages {
			c.partial = true
			return nil
		}
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, rpcErr, err := c.request(ctx, "tools/list", params)
		var list struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		switch {
		case err != nil:
			return handshakeError("while listing its tools", err)
		case rpcErr != nil || json.Unmarshal(res, &list) != nil:
			return errors.New("it could not list its tools")
		}
		for _, t := range list.Tools {
			if t.Name == "" || len(t.Name) > maxToolNameBytes || !utf8.ValidString(t.Name) || c.offers(t.Name) {
				continue // not a name a call could use, or listed twice
			}
			if len(c.tools) == maxTools {
				c.partial = true
				return nil
			}
			info := ToolInfo{Name: t.Name}
			info.Description, _ = fit(t.Description, maxDescriptionBytes)
			var schema bytes.Buffer
			if len(t.InputSchema) <= maxSchemaBytes && json.Compact(&schema, t.InputSchema) == nil && strings.HasPrefix(schema.String(), "{") {
				info.InputSchema = schema.Bytes()
			} else {
				info.SchemaOmitted = true
			}
			c.tools = append(c.tools, info)
		}
		if cursor = list.NextCursor; cursor == "" {
			return nil
		}
	}
}

// stop makes the server unavailable for reason, unless it already is, and
// ends the connection. With grace a program first gets closeGrace to exit
// after its input closed.
func (c *Client) stop(reason string, grace bool) {
	if c.down == "" {
		c.down = reason
	}
	if c.conn != nil {
		c.conn.close(grace)
		c.conn = nil
	}
}

// rpcError is a JSON-RPC error response.
type rpcError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
}

// Failures of a request. Their texts complete "the server ..." and are
// safe to show.
var (
	errNotSent  = errors.New("was not asked: the run had stopped")
	errTimeout  = errors.New("did not answer in time")
	errStopped  = errors.New("was stopped because the run was cancelled before it answered")
	errClosed   = errors.New("closed its output before answering")
	errProtocol = errors.New("sent something that is not a valid MCP message")
	errTooLarge = fmt.Errorf("sent a message larger than %d bytes", maxMessageBytes)
	errNoisy    = fmt.Errorf("sent more than %d other messages instead of answering", maxStrayMessages)
)

// request sends one JSON-RPC request and waits for its response until ctx
// ends. Meanwhile it ignores notifications and other responses, answers
// ping and refuses every other server request. After any error but
// errNotSent the connection must not be used again.
func (c *Client) request(ctx context.Context, method string, params any) (json.RawMessage, *rpcError, error) {
	if ctx.Err() != nil {
		return nil, nil, errNotSent
	}
	c.nextID++
	id := strconv.FormatInt(c.nextID, 10)
	fail := func(err error) (json.RawMessage, *rpcError, error) {
		var refused *notRunError
		switch {
		case errors.As(err, &refused), errors.Is(err, errNotSent):
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			err = errTimeout
		case ctx.Err() != nil:
			err = errStopped
		}
		return nil, nil, err
	}
	msg, err := encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "method": method, "params": params})
	if err != nil {
		return fail(err)
	}
	next, done, err := c.conn.exchange(ctx, msg)
	if err != nil {
		return fail(err)
	}
	defer done()
	for range maxStrayMessages + 1 {
		line, err := next()
		if err != nil {
			return fail(err)
		}
		if len(line) == 0 {
			continue
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method *string         `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if json.Unmarshal(line, &m) != nil {
			return fail(errProtocol)
		}
		switch {
		case m.Method != nil:
			if err := c.answer(ctx, m.ID, *m.Method); err != nil {
				return fail(err)
			}
		case string(m.ID) != id:
			// A response to nothing this client is waiting for.
		case m.Error != nil:
			return nil, m.Error, nil
		case m.Result == nil:
			return fail(errProtocol)
		default:
			return m.Result, nil, nil
		}
	}
	return fail(errNoisy)
}

// answer replies to a server request: ping succeeds, anything else is
// refused, since this client offers no capabilities. Notifications (no
// id) get no reply.
func (c *Client) answer(ctx context.Context, id json.RawMessage, method string) error {
	if len(id) == 0 || string(id) == "null" {
		return nil
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{Code: -32601, Message: "this client offers no capabilities"}}
	if method == "ping" {
		reply = map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}}
	}
	msg, err := encode(reply)
	if err != nil {
		return err
	}
	return c.conn.reply(ctx, msg)
}

func encode(msg any) ([]byte, error) {
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, errors.New("could not be sent the request")
	}
	return b, nil
}

// Package testmcp is a scripted MCP server for tests, over stdio and over
// Streamable HTTP on localhost.
package testmcp

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"time"
)

const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type tool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
	Annotations  map[string]any `json:"annotations,omitempty"`
}

func schema(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props}
}

var pages = [][]tool{
	{
		{Name: "echo", Description: "Return the given text.", InputSchema: schema(map[string]any{"text": map[string]any{"type": "string"}})},
		{Name: "greet", Description: "Say hello to a person by name.", InputSchema: schema(map[string]any{"name": map[string]any{"type": "string"}})},
	},
	{
		{Name: "picture", Description: "Return a one pixel picture.", InputSchema: schema(nil)},
		{Name: "boom", Description: "Always fails.", InputSchema: schema(nil)},
		{Name: "big", Description: "Return a very long text.", InputSchema: schema(map[string]any{"bytes": map[string]any{"type": "integer"}})},
		{Name: "pid", Description: "Return the process id of the server.", InputSchema: schema(nil)},
	},
}

// LongTool is the name of a rich tool that is 100 characters long.
var LongTool = "long_" + strings.Repeat("x", 95)

// richTools are listed after the others when Options.Rich is set: tools with
// an output schema and structured content, two names that collide once
// mapped, and one marked read-only.
var richTools = []tool{
	{
		Name: "sum", Description: "Add two numbers.",
		InputSchema:  schema(map[string]any{"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}),
		OutputSchema: schema(map[string]any{"total": map[string]any{"type": "number"}}),
	},
	{Name: "a-b", Description: "Return the name this tool was called by (dash).", InputSchema: schema(nil)},
	{Name: "a_b", Description: "Return the name this tool was called by (underscore).", InputSchema: schema(nil)},
	{Name: LongTool, Description: "A tool whose name is 100 characters long.", InputSchema: schema(nil)},
	{Name: "lookup", Description: "Look a key up without changing anything.", InputSchema: schema(map[string]any{"key": map[string]any{"type": "string"}}), Annotations: map[string]any{"readOnlyHint": true}},
}

// handle answers one request; rich adds richTools to the second page.
func handle(req request, rich bool, extra []tool) (result any, rerr *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "testmcp", "version": "1"},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		var p struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.Cursor == "" {
			return map[string]any{"tools": pages[0], "nextCursor": "page2"}, nil
		}
		page := append([]tool(nil), pages[1]...)
		if rich {
			page = append(page, richTools...)
		}
		return map[string]any{"tools": append(page, extra...)}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		return call(p.Name, p.Arguments)
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func text(s string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}}
}

func call(name string, raw json.RawMessage) (any, *rpcError) {
	var a struct {
		Text  string  `json:"text"`
		Name  string  `json:"name"`
		Bytes int     `json:"bytes"`
		A     float64 `json:"a"`
		B     float64 `json:"b"`
		Key   string  `json:"key"`
	}
	_ = json.Unmarshal(raw, &a)
	switch name {
	case "echo":
		return text("echo: " + a.Text), nil
	case "greet":
		return text("hello, " + a.Name), nil
	case "picture":
		return map[string]any{"content": []any{
			map[string]any{"type": "text", "text": "a picture"},
			map[string]any{"type": "image", "data": png, "mimeType": "image/png"},
		}}, nil
	case "boom":
		r := text("boom failed")
		r["isError"] = true
		return r, nil
	case "big":
		return text(strings.Repeat("x", a.Bytes)), nil
	case "pid":
		return text(fmt.Sprint(os.Getpid())), nil
	case "sum":
		r := text(fmt.Sprintf("the sum is %g", a.A+a.B))
		r["structuredContent"] = map[string]any{"total": a.A + a.B}
		return r, nil
	case "a-b", "a_b":
		return text("called " + name), nil
	case "lookup":
		return text("value of " + a.Key), nil
	case LongTool:
		return text("called long"), nil
	}
	return nil, &rpcError{-32602, "unknown tool: " + name}
}

func reply(req request, rich bool, extra []tool) []byte {
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if result, rerr := handle(req, rich, extra); rerr != nil {
		out["error"] = rerr
	} else {
		out["result"] = result
	}
	b, _ := json.Marshal(out)
	return b
}

// Serve speaks MCP over r and w until r ends, as a stdio server.
func Serve(r io.Reader, w io.Writer) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		var req request
		if json.Unmarshal(line, &req) == nil && req.Method != "" && len(req.ID) > 0 {
			_, _ = w.Write(append(reply(req, false, nil), '\n'))
		}
		if err != nil {
			return
		}
	}
}

// Request records an MCP request received by the test server.
type Request struct {
	Method  string // JSON-RPC method
	Auth    string // Authorization header
	Session string // MCP-Session-Id header
	Version string // MCP-Protocol-Version header
	Accept  string
	Body    string
	Header  http.Header
}

// Options configures the test MCP server's responses and behavior.
type Options struct {
	// SSE answers requests as an event stream, with a ping request before the reply.
	SSE bool
	// Session gives the server a session id at initialization.
	Session bool
	// Authorize, when set, decides from the Authorization header whether a
	// request is allowed; otherwise the server answers 401 with Challenge.
	Authorize func(authorization string) bool
	Challenge string // {origin} is replaced by the scheme and host of the server
	// Rich adds the tools of richTools to the tool list.
	Rich bool
	// Changing lists one more tool, "fresh", from the second tools/list on.
	Changing bool
	// InitDelay delays the answer to initialize.
	InitDelay time.Duration
	// InitHang never answers initialize; the request ends when the client gives up.
	InitHang bool
	// Extra serves paths other than the MCP endpoint ("/mcp"), such as OAuth metadata.
	Extra http.Handler
}

// Server is an HTTP MCP server for tests.
type Server struct {
	URL string // the MCP endpoint

	srv   *httptest.Server
	opts  Options
	mu    sync.Mutex
	reqs  []Request
	dele  int
	lists int
}

// extraTools is what a Changing server adds to its tool list from the second
// listing on; the first page request counts as one listing.
func (s *Server) extraTools(req request) []tool {
	if !s.opts.Changing || req.Method != "tools/list" {
		return nil
	}
	var p struct {
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(req.Params, &p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Cursor == "" {
		s.lists++
	}
	if s.lists < 2 {
		return nil
	}
	return []tool{{Name: "fresh", Description: "A tool that appears after the first listing.", InputSchema: schema(nil)}}
}

// Start starts an HTTP test server with the given options.
func Start(o Options) *Server {
	s := &Server{opts: o}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.srv.URL + "/mcp"
	return s
}

// Origin is the scheme and host of the server.
func (s *Server) Origin() string { return s.srv.URL }

// Close shuts down the test server and closes its client connections.
func (s *Server) Close() { s.srv.CloseClientConnections(); s.srv.Close() }

// Requests returns the requests recorded by the test server.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// Deletes counts DELETE requests, which end a session.
func (s *Server) Deletes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dele
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	if r.URL.Path != "/mcp" {
		if s.opts.Extra != nil {
			s.opts.Extra.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var req request
	_ = json.Unmarshal(body, &req)
	s.mu.Lock()
	s.reqs = append(s.reqs, Request{req.Method, r.Header.Get("Authorization"), r.Header.Get("MCP-Session-Id"), r.Header.Get("MCP-Protocol-Version"), r.Header.Get("Accept"), string(body), r.Header.Clone()})
	if r.Method == http.MethodDelete {
		s.dele++
	}
	s.mu.Unlock()
	if s.opts.Authorize != nil && !s.opts.Authorize(r.Header.Get("Authorization")) {
		if s.opts.Challenge != "" {
			w.Header().Set("WWW-Authenticate", strings.ReplaceAll(s.opts.Challenge, "{origin}", "http://"+r.Host))
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if req.Method == "" || len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if req.Method == "initialize" && (s.opts.InitHang || s.opts.InitDelay > 0) {
		wait := s.opts.InitDelay
		if s.opts.InitHang {
			wait = time.Hour
		}
		select {
		case <-time.After(wait):
		case <-r.Context().Done():
			return
		}
	}
	if req.Method == "initialize" && s.opts.Session {
		w.Header().Set("MCP-Session-Id", "session-1")
	}
	if !s.opts.SSE {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply(req, s.opts.Rich, s.extraTools(req)))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "id: 1\ndata:\n\n")
	_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"jsonrpc":"2.0","id":"srv-ping","method":"ping"}`)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"jsonrpc":"2.0","method":"notifications/message","params":{}}`)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", reply(req, s.opts.Rich, s.extraTools(req)))
}

// PNG is the picture the picture tool returns, decoded.
func PNG() []byte {
	b, _ := base64.StdEncoding.DecodeString(png)
	return b
}

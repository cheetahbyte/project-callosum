package testmcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
)

// Options configures the test MCP server's responses and behavior.
type Options struct {
	// Authorize, when set, decides from the Authorization header whether a
	// request is allowed; otherwise the server answers 401 with Challenge.
	Authorize func(authorization string) bool
	Challenge string // {origin} is replaced by the scheme and host of the server
	// Extra serves paths other than the MCP endpoint ("/mcp"), such as OAuth metadata.
	Extra http.Handler
}

// Server is an HTTP MCP server for tests.
type Server struct {
	URL string // the MCP endpoint

	srv  *httptest.Server
	opts Options
}

// Start starts an HTTP test server with the given options.
func Start(o Options) *Server {
	s := &Server{opts: o}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.srv.URL + "/mcp"
	return s
}

// Close shuts down the test server and closes its client connections.
func (s *Server) Close() { s.srv.CloseClientConnections(); s.srv.Close() }

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		if s.opts.Extra != nil {
			s.opts.Extra.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}
	if s.opts.Authorize != nil && !s.opts.Authorize(r.Header.Get("Authorization")) {
		if s.opts.Challenge != "" {
			w.Header().Set("WWW-Authenticate", strings.ReplaceAll(s.opts.Challenge, "{origin}", "http://"+r.Host))
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || req.Method != "initialize" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "testmcp", "version": "1"},
	}})
}

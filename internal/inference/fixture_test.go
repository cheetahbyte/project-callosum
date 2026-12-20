package inference

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const fixtureToken = "fixture-token-not-a-secret"

// fixture is a loopback Soma server whose /v1/stream behaviour each test
// scripts. It speaks Soma protocol 2 as the pinned client expects.
type fixture struct {
	t      *testing.T
	srv    *httptest.Server
	stream func(s *session) // runs for each authorized POST /v1/stream

	mu          sync.Mutex
	requests    []string // "METHOD path" of every request
	streamPosts int      // authorized POST /v1/stream requests
	dispatches  int      // streams that started (sent a stream id)
	bodies      []wire.StreamRequest
	aborts      chan string

	// GET /v1/info answers info, infoRaw or a redirect to infoRedirect; with
	// none set it is not found. The last authorized request is recorded.
	info         *wire.Info
	infoRaw      string
	infoRedirect string
	infoUpstream string
	infoMethod   string
	infoHeader   http.Header
}

func newFixture(t *testing.T, stream func(s *session)) *fixture {
	t.Helper()
	f := &fixture{t: t, stream: stream, aborts: make(chan string, 4)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) config() Config {
	return Config{Endpoint: f.srv.URL, Token: fixtureToken, Upstream: "scripted", Model: "test-model"}
}

func (f *fixture) counts() (requests, streamPosts, dispatches int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests), f.streamPosts, f.dispatches
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+fixtureToken {
		// Echo the presented credential, as a careless server might.
		writeSomaError(w, http.StatusUnauthorized, wire.Error{Kind: "auth", Message: "unknown token " + r.Header.Get("Authorization")})
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/whoami":
		w.Header().Set(wire.HeaderProtocol, "2")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"user":"fixture"}`)
	case "GET /v1/info":
		f.mu.Lock()
		f.infoUpstream, f.infoMethod, f.infoHeader = r.URL.Query().Get("upstream"), r.Method, r.Header.Clone()
		f.mu.Unlock()
		w.Header().Set(wire.HeaderProtocol, "2")
		switch {
		case f.infoRedirect != "":
			http.Redirect(w, r, f.infoRedirect, http.StatusFound)
		case f.infoRaw != "":
			_, _ = io.WriteString(w, f.infoRaw)
		case f.info != nil:
			_ = json.NewEncoder(w).Encode(f.info)
		default:
			http.NotFound(w, r)
		}
	case "POST /v1/abort":
		var a wire.Abort
		_ = json.NewDecoder(r.Body).Decode(&a)
		w.Header().Set(wire.HeaderProtocol, "2")
		w.WriteHeader(http.StatusNoContent)
		f.aborts <- a.Stream
	case "POST /v1/stream":
		var body wire.StreamRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSomaError(w, http.StatusBadRequest, wire.Error{Kind: "other", Message: "bad body"})
			return
		}
		f.mu.Lock()
		f.streamPosts++
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()
		f.stream(&session{f: f, w: w, r: r})
	default:
		http.NotFound(w, r)
	}
}

func writeSomaError(w http.ResponseWriter, status int, e wire.Error) {
	if !e.Provider && e.Status == 0 {
		e.Status = status
	}
	w.Header().Set(wire.HeaderProtocol, "2")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}

// session scripts one stream response.
type session struct {
	f *fixture
	w http.ResponseWriter
	r *http.Request
}

const streamID = "stream-1"

func (s *session) start() {
	s.w.Header().Set(wire.HeaderProtocol, "2")
	s.w.Header().Set("Content-Type", "application/x-ndjson")
	s.f.mu.Lock()
	s.f.dispatches++
	s.f.mu.Unlock()
	s.line(wire.Line{Stream: streamID})
}

func (s *session) line(l wire.Line) {
	b, _ := json.Marshal(l)
	s.raw(string(b) + "\n")
}

func (s *session) raw(data string) {
	// A failed write means the client went away; the test observes that.
	_, _ = io.WriteString(s.w, data)
	_ = http.NewResponseController(s.w).Flush()
}

func (s *session) delta(kind soma.DeltaKind, text string) {
	s.line(wire.Line{Delta: &wire.Delta{Kind: string(kind), Text: text}})
}

func (s *session) text(t string) { s.delta(soma.DeltaText, t) }

func (s *session) done(m soma.Message, e *wire.Error) {
	m.Role = soma.RoleAssistant
	s.line(wire.Line{Done: true, Message: &m, Error: e})
}

// awaitAbort blocks until the client asks to abort this stream.
func (s *session) awaitAbort() bool {
	select {
	case id := <-s.f.aborts:
		return id == streamID
	case <-s.r.Context().Done():
		return false
	case <-time.After(10 * time.Second):
		return false
	}
}

func reply(text string, stop soma.StopReason, u *soma.Usage) soma.Message {
	var blocks []soma.Block
	if text != "" {
		blocks = []soma.Block{{Type: soma.BlockText, Text: text}}
	}
	return soma.Message{Blocks: blocks, StopReason: stop, Usage: u, Model: "test-model"}
}

// recorder collects observed events in order.
type recorder struct {
	mu     sync.Mutex
	events []Event
	onText func(string) // called for each text event, inside the observer
}

func (r *recorder) observe(e Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	on := r.onText
	r.mu.Unlock()
	if e.Kind == EventText && on != nil {
		on(e.Text)
	}
}

func (r *recorder) all() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Event(nil), r.events...)
}

func (r *recorder) states() []State {
	var out []State
	for _, e := range r.all() {
		if e.Kind == EventState {
			out = append(out, e.State)
		}
	}
	return out
}

func (r *recorder) texts() []string {
	var out []string
	for _, e := range r.all() {
		if e.Kind == EventText {
			out = append(out, e.Text)
		}
	}
	return out
}

func deadlineCtx(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ctx, cancel
}

// agentCall returns call for an agent run and nil for a text-only run.
func agentCall(agent bool, call toolHandler) toolHandler {
	if agent {
		return call
	}
	return nil
}

// kindName names a run kind for subtests.
func kindName(agent bool) string {
	if agent {
		return "agent"
	}
	return "text-only"
}

// wantOutside is the fixed result of a file-tool call whose path is not
// workspace-relative, written out independently of the implementation.
const wantOutside = "rejected: file tools take a path relative to the workspace; use shell for anything outside it"

// runAgent is an ephemeral agent run: RunEphemeral with call as its tool
// handler.
func runAgent(ctx context.Context, cfg Config, prompt string, obs Observer, call toolHandler) (Result, error) {
	return RunEphemeral(ctx, cfg, prompt, obs, Tools{Call: call})
}

//go:build darwin || linux

package hosted_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	somawire "github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// somaToken is an obviously fake bearer token the fixture accepts.
const somaToken = "fixture-token-not-a-secret"

// somaFixture is a loopback Soma server speaking protocol 2, as the pinned
// Soma client expects. Each test scripts its POST /v1/stream behaviour.
type somaFixture struct {
	t      *testing.T
	srv    *httptest.Server
	stream func(s *somaSession) // runs for each authorized POST /v1/stream
	// request, when set before the first stream, sees each model request.
	request func(somawire.Request)
	// other, when set before the first request, serves every other route.
	other http.HandlerFunc

	// dispatched receives one value per stream that sent its stream ID.
	dispatched chan struct{}
	aborts     chan string

	mu          sync.Mutex
	streamPosts int // authorized POST /v1/stream requests
	dispatches  int // streams that started (sent a stream ID)
}

func newSoma(t *testing.T, stream func(s *somaSession)) *somaFixture {
	t.Helper()
	f := &somaFixture{t: t, stream: stream, dispatched: make(chan struct{}, 8), aborts: make(chan string, 8)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *somaFixture) config() inference.Config {
	return inference.Config{Endpoint: f.srv.URL, Token: somaToken, Upstream: "scripted", Model: "test-model"}
}

// counts reports the authorized stream POSTs and dispatched streams.
func (f *somaFixture) counts() (streamPosts, dispatches int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streamPosts, f.dispatches
}

func (f *somaFixture) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+somaToken {
		// Echo the presented credential, as a careless server might.
		writeSomaError(w, http.StatusUnauthorized, somawire.Error{Kind: "auth", Message: "unknown token " + r.Header.Get("Authorization")})
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/whoami":
		w.Header().Set(somawire.HeaderProtocol, "2")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"user":"fixture"}`)
	case "POST /v1/abort":
		var a somawire.Abort
		_ = json.NewDecoder(r.Body).Decode(&a) // an undecodable abort still counts as one
		w.Header().Set(somawire.HeaderProtocol, "2")
		w.WriteHeader(http.StatusNoContent)
		f.aborts <- a.Stream
	case "POST /v1/stream":
		var body somawire.StreamRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSomaError(w, http.StatusBadRequest, somawire.Error{Kind: "other", Message: "bad body"})
			return
		}
		f.mu.Lock()
		f.streamPosts++
		f.mu.Unlock()
		if f.request != nil {
			f.request(body.Request)
		}
		f.stream(&somaSession{f: f, w: w, r: r, quit: f.t.Context().Done()})
	default:
		if f.other != nil {
			f.other(w, r)
			return
		}
		http.NotFound(w, r)
	}
}

func writeSomaError(w http.ResponseWriter, status int, e somawire.Error) {
	if !e.Provider && e.Status == 0 {
		e.Status = status
	}
	w.Header().Set(somawire.HeaderProtocol, "2")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e) // the client went away; the test observes that
}

const somaStreamID = "stream-1"

// somaSession scripts one stream response.
type somaSession struct {
	f    *somaFixture
	w    http.ResponseWriter
	r    *http.Request
	quit <-chan struct{} // closed when the test ends
}

func (s *somaSession) start() {
	s.w.Header().Set(somawire.HeaderProtocol, "2")
	s.w.Header().Set("Content-Type", "application/x-ndjson")
	s.f.mu.Lock()
	s.f.dispatches++
	s.f.mu.Unlock()
	s.line(somawire.Line{Stream: somaStreamID})
	s.f.dispatched <- struct{}{}
}

func (s *somaSession) line(l somawire.Line) {
	b, _ := json.Marshal(l) //nolint:errchkjson // a plain struct always marshals
	// A failed write means the client went away; the test observes that.
	_, _ = io.WriteString(s.w, string(b)+"\n")
	_ = http.NewResponseController(s.w).Flush()
}

func (s *somaSession) text(t string) {
	s.line(somawire.Line{Delta: &somawire.Delta{Kind: string(soma.DeltaText), Text: t}})
}

func (s *somaSession) done(text string, stop soma.StopReason, e *somawire.Error) {
	m := soma.Message{
		Role:       soma.RoleAssistant,
		Blocks:     []soma.Block{{Type: soma.BlockText, Text: text}},
		StopReason: stop,
		Usage:      &soma.Usage{Input: 7, Output: 5},
		Model:      "test-model",
	}
	s.line(somawire.Line{Done: true, Message: &m, Error: e})
}

// wait blocks until the test releases the next step. It is false when the
// stream's request or the test ended first.
func (s *somaSession) wait(release <-chan struct{}) bool {
	select {
	case <-release:
		return true
	case <-s.r.Context().Done():
		return false
	case <-s.quit:
		return false
	}
}

// awaitAbort blocks until the client asks to abort this stream ("abort")
// or the stream's request ends ("request ended").
func (s *somaSession) awaitAbort() string {
	select {
	case id := <-s.f.aborts:
		if id != somaStreamID {
			return "abort of " + id
		}
		return "abort"
	case <-s.r.Context().Done():
		return "request ended"
	case <-s.quit:
		return "test ended"
	}
}

// scripted streams parts one per release, then completes with their
// concatenation on one more release.
func scripted(parts []string, release <-chan struct{}) func(*somaSession) {
	return func(s *somaSession) {
		s.start()
		for _, p := range parts {
			if !s.wait(release) {
				return
			}
			s.text(p)
		}
		if !s.wait(release) {
			return
		}
		s.done(strings.Join(parts, ""), soma.StopEnd, nil)
	}
}

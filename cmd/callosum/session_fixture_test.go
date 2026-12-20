package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// built is the real callosum command, built once for the test process by
// sessionBinary into dir, which TestMain creates and removes. The
// session's turns run the session's own executable, so its tests cannot
// use the re-executed test binary.
var built struct {
	once sync.Once
	dir  string
	path string
	err  error
}

// sessionBinary returns the path of the built callosum command, building
// it on first use.
func sessionBinary(t *testing.T) string {
	t.Helper()
	built.once.Do(func() {
		built.path = filepath.Join(built.dir, "callosum")
		build := exec.Command("go", "build", "-o", built.path, "github.com/cheetahbyte/project-callosum/cmd/callosum") //nolint:gosec,noctx // Builds this module's command once, outside any one test's lifetime.
		if out, err := build.CombinedOutput(); err != nil {
			built.err = fmt.Errorf("build callosum: %w\n%s", err, out)
		}
	})
	if built.err != nil {
		t.Fatal(built.err)
	}
	return built.path
}

// runWithSessionDir runs the tests with a directory for sessionBinary.
func runWithSessionDir(m *testing.M) int {
	dir, err := os.MkdirTemp("", "callosum-test")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	built.dir = dir
	return m.Run()
}

// sessionWait is the generous deadline for anything a session test waits for.
const sessionWait = 30 * time.Second

// provider is a loopback Soma gateway that streams. reply writes the
// response to request n after the stream has started.
type provider struct {
	t       *testing.T
	srv     *httptest.Server
	reply   func(n int, s *liveStream)
	mu      sync.Mutex
	reqs    []wire.Request
	arrived chan int
	aborts  chan struct{}
}

func newProvider(t *testing.T, reply func(n int, s *liveStream)) *provider {
	t.Helper()
	p := &provider{t: t, reply: reply, arrived: make(chan int, 16), aborts: make(chan struct{}, 16)}
	p.srv = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *provider) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Soma-Protocol", "2")
	if r.URL.Path == "/v1/abort" {
		w.WriteHeader(http.StatusNoContent)
		p.aborts <- struct{}{}
		return
	}
	var body wire.StreamRequest
	if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
		p.t.Error("unexpected request")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	n := len(p.reqs)
	p.reqs = append(p.reqs, body.Request)
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-ndjson")
	s := &liveStream{t: p.t, w: w, r: r, aborts: p.aborts}
	s.line(`{"stream":"work"}`)
	p.arrived <- n
	p.reply(n, s)
}

// latest returns the text of each message of the latest request.
func (p *provider) latest() []string {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		p.t.Fatal("no request")
	}
	var out []string
	for _, m := range p.reqs[len(p.reqs)-1].Messages {
		out = append(out, m.Text())
	}
	return out
}

// afterTools reports whether request n follows up tool results, rather
// than a prompt.
func (p *provider) afterTools(n int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	msgs := p.reqs[n].Messages
	return len(msgs) > 0 && msgs[len(msgs)-1].Role == soma.RoleTool
}

func (p *provider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.reqs)
}

// next waits for request n to arrive.
func (p *provider) next(n int) {
	p.t.Helper()
	select {
	case got := <-p.arrived:
		if got != n {
			p.t.Fatalf("request %d arrived, want %d", got, n)
		}
	case <-time.After(sessionWait):
		p.t.Fatalf("request %d did not arrive", n)
	}
}

// env is a complete environment for the command: p as the provider, a
// private history and nothing else.
func (p *provider) env(t *testing.T, extra ...string) []string {
	t.Helper()
	return append([]string{
		"SOMA_URL=" + p.srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model",
		"CALLOSUM_HOME=" + t.TempDir(), "TERM=xterm-256color",
	}, extra...)
}

// liveStream writes one ndjson response.
type liveStream struct {
	t      *testing.T
	w      http.ResponseWriter
	r      *http.Request
	aborts <-chan struct{}
	sent   string
}

func (s *liveStream) line(line string) {
	if _, err := fmt.Fprintln(s.w, line); err != nil {
		s.t.Errorf("write fixture response: %v", err)
	}
	_ = http.NewResponseController(s.w).Flush()
}

func (s *liveStream) text(text string) {
	b, _ := json.Marshal(text)
	s.line(`{"delta":{"kind":"text","text":` + string(b) + `}}`)
	s.sent += text
}

func (s *liveStream) settle(stop, failure string) {
	b, _ := json.Marshal(s.sent)
	s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":` + string(b) + `}],"stopReason":"` + stop + `"}` + failure + `}`)
}

// calls settles the reply as a request for the tool calls in blocks.
func (s *liveStream) calls(blocks ...string) {
	s.line(`{"done":true,"message":` + calls("", blocks...) + `}`)
}

func (s *liveStream) answer(text string) {
	s.text(text)
	s.settle("stop", "")
}

// block holds the stream open until the client aborts or disconnects.
func (s *liveStream) block() {
	select {
	case <-s.aborts:
		s.settle("aborted", `,"error":{"kind":"other","message":"context canceled"}`)
	case <-s.r.Context().Done():
	}
}

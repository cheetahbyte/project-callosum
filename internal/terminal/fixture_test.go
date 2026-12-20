package terminal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// callosumBin is the real callosum command, built once for the package.
var callosumBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "callosum-terminal-test")
	if err != nil {
		panic(err)
	}
	callosumBin = filepath.Join(dir, "callosum")
	build := exec.Command("go", "build", "-o", callosumBin, "github.com/cheetahbyte/project-callosum/cmd/callosum") //nolint:gosec,noctx // Builds this module's command before any test runs.
	if out, err := build.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("build callosum: %v\n%s", err, out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// wait is the generous deadline for anything a test waits for.
const wait = 30 * time.Second

// provider is a loopback Soma gateway. reply writes the response to
// request n after the stream has started.
type provider struct {
	t       *testing.T
	srv     *httptest.Server
	reply   func(n int, s *stream)
	mu      sync.Mutex
	reqs    []wire.Request
	arrived chan int // request numbers as they arrive
	aborts  chan struct{}
}

func newProvider(t *testing.T, reply func(n int, s *stream)) *provider {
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
	s := &stream{t: p.t, w: w, r: r, aborts: p.aborts}
	s.line(`{"stream":"work"}`)
	p.arrived <- n
	p.reply(n, s)
}

func (p *provider) requests() []wire.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]wire.Request(nil), p.reqs...)
}

// texts returns the text of each message of request n.
func (p *provider) texts(n int) []string {
	reqs := p.requests()
	if n >= len(reqs) {
		p.t.Fatalf("no request %d among %d", n, len(reqs))
	}
	var out []string
	for _, m := range reqs[n].Messages {
		out = append(out, m.Text())
	}
	return out
}

// setenv points the callosum command at p, with a private history.
func (p *provider) setenv(t *testing.T) {
	t.Helper()
	t.Setenv("SOMA_URL", p.srv.URL)
	t.Setenv("SOMA_TOKEN", "fixture-token")
	t.Setenv("SOMA_UPSTREAM", "fixture")
	t.Setenv("SOMA_MODEL", "test-model")
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	t.Chdir(t.TempDir())
}

// stream writes one ndjson response.
type stream struct {
	t      *testing.T
	w      http.ResponseWriter
	r      *http.Request
	aborts <-chan struct{}
	sent   string
}

func (s *stream) line(line string) {
	if _, err := fmt.Fprintln(s.w, line); err != nil {
		s.t.Errorf("write fixture response: %v", err)
	}
	_ = http.NewResponseController(s.w).Flush()
}

// text streams a text delta.
func (s *stream) text(text string) {
	b, _ := json.Marshal(text)
	s.line(`{"delta":{"kind":"text","text":` + string(b) + `}}`)
	s.sent += text
}

// done settles the reply with the streamed text.
func (s *stream) done() {
	b, _ := json.Marshal(s.sent)
	s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":` + string(b) + `}],"stopReason":"stop"}}`)
}

// answer streams text and settles it.
func (s *stream) answer(text string) {
	s.text(text)
	s.done()
}

// block holds the stream open until the client aborts or disconnects,
// then settles an aborted reply with the streamed text.
func (s *stream) block() {
	select {
	case <-s.aborts:
	case <-s.r.Context().Done():
		return
	}
	b, _ := json.Marshal(s.sent)
	s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":` + string(b) + `}],"stopReason":"aborted"},"error":{"kind":"other","message":"context canceled"}}`)
}

// collect gathers a turn's events.
type collect struct {
	mu     sync.Mutex
	events []Event
}

func (c *collect) observe(e Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func (c *collect) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, e := range c.events {
		if e.Kind == EventText {
			b.WriteString(e.Text)
		}
	}
	return b.String()
}

func (c *collect) notices() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, e := range c.events {
		if e.Kind == EventNotice {
			out = append(out, e.Text)
		}
	}
	return out
}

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

	"github.com/cheetahbyte/soma/pkg/wire"
)

// tuiBin and callosumBin are the real commands, built side by side once
// for the package, so that callosum-tui finds callosum next to itself.
var tuiBin, callosumBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "callosum-tui-test")
	if err != nil {
		panic(err)
	}
	tuiBin, callosumBin = filepath.Join(dir, "callosum-tui"), filepath.Join(dir, "callosum")
	for bin, pkg := range map[string]string{tuiBin: "cmd/callosum-tui", callosumBin: "cmd/callosum"} {
		build := exec.Command("go", "build", "-o", bin, "github.com/cheetahbyte/project-callosum/"+pkg) //nolint:gosec,noctx // Builds this module's commands before any test runs.
		if out, err := build.CombinedOutput(); err != nil {
			panic(fmt.Sprintf("build %s: %v\n%s", pkg, err, out))
		}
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
	arrived chan int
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
	case <-time.After(wait):
		p.t.Fatalf("request %d did not arrive", n)
	}
}

// env is a complete environment for the commands: p as the provider, a
// private history and nothing else.
func (p *provider) env(t *testing.T, extra ...string) []string {
	t.Helper()
	return append([]string{
		"SOMA_URL=" + p.srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model",
		"CALLOSUM_HOME=" + t.TempDir(), "TERM=xterm-256color",
	}, extra...)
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

func (s *stream) text(text string) {
	b, _ := json.Marshal(text)
	s.line(`{"delta":{"kind":"text","text":` + string(b) + `}}`)
	s.sent += text
}

func (s *stream) settle(stop, failure string) {
	b, _ := json.Marshal(s.sent)
	s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":` + string(b) + `}],"stopReason":"` + stop + `"}` + failure + `}`)
}

func (s *stream) answer(text string) {
	s.text(text)
	s.settle("stop", "")
}

// block holds the stream open until the client aborts or disconnects.
func (s *stream) block() {
	select {
	case <-s.aborts:
		s.settle("aborted", `,"error":{"kind":"other","message":"context canceled"}`)
	case <-s.r.Context().Done():
	}
}

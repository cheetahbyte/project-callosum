package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// These tests use the runtime as an embedding program would: no command,
// no terminal, no child process, no process environment and no current
// directory. Every path and setting is passed explicitly.

// scripted is a loopback Soma gateway that answers request n with step(n).
// A reply starting with "error:" is a server error whose message is the rest.
// step runs on the server's goroutines: it may block to gate a run, and
// must report failures with t.Error, never t.Fatal.
type scripted struct {
	t         *testing.T
	step      func(n int, req wire.Request) string
	mu        sync.Mutex
	reqs      []wire.Request
	upstreams []string
	srv       *httptest.Server
}

func newScripted(t *testing.T, step func(n int, req wire.Request) string) *scripted {
	t.Helper()
	return newScriptedWithCatalog(t, step, nil)
}

func newScriptedWithCatalog(t *testing.T, step func(n int, req wire.Request) string, get http.HandlerFunc) *scripted {
	t.Helper()
	s := &scripted{t: t, step: step}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if get != nil && r.URL.Path != "/v1/stream" && r.URL.Path != "/v1/abort" {
			get(w, r)
			return
		}
		s.serve(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *scripted) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/abort" {
		// A cancelled run aborts its request; the fixture has nothing to stop.
		w.Header().Set("Soma-Protocol", "2")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var body wire.StreamRequest
	if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
		s.t.Error("unexpected request")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	n := len(s.reqs)
	s.reqs = append(s.reqs, body.Request)
	s.upstreams = append(s.upstreams, body.Upstream)
	s.mu.Unlock()
	reply := s.step(n, body.Request)
	w.Header().Set("Soma-Protocol", "2")
	if msg, ok := strings.CutPrefix(reply, "error:"); ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(wire.Error{Kind: "server", Status: http.StatusInternalServerError, Message: msg})
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	_, _ = fmt.Fprintln(w, `{"stream":"work"}`)
	_, _ = fmt.Fprintln(w, `{"done":true,"message":`+reply+`}`)
}

// requests returns the requests received so far.
func (s *scripted) requests() []wire.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wire.Request(nil), s.reqs...)
}

func (s *scripted) requestedUpstreams() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.upstreams...)
}

// model is the model configuration that reaches this gateway.
func (s *scripted) model() inference.Config {
	return inference.Config{Endpoint: s.srv.URL, Token: "fixture-token", Upstream: "fixture", Model: "test-model"}
}

func callBlock(id, name, args string) string {
	return fmt.Sprintf(`{"type":"tool_call","callId":%q,"name":%q,"args":%s}`, id, name, args)
}

// calls is an assistant reply asking for tools.
func calls(blocks ...string) string {
	return `{"role":"assistant","blocks":[` + strings.Join(blocks, ",") + `],"stopReason":"tool_calls"}`
}

func answer(text string) string {
	return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"}`, text)
}

// lastText returns the text of the last message of req, such as a tool
// result or the prompt.
func lastText(req wire.Request) string {
	msg := req.Messages[len(req.Messages)-1]
	var b strings.Builder
	for _, block := range msg.Blocks {
		b.WriteString(block.Text)
	}
	return b.String()
}

// host returns a runtime with its own data directory and workspace, and
// both paths. seams may be the zero value.
func host(t *testing.T, seams runtime.Seams) (rt *runtime.Runtime, workspace, dataDir string) {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir = filepath.Join(t.TempDir(), "data")
	return runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: seams}), workspace, dataDir
}

// deadline returns a context that bounds a run in tests.
func deadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// events collects the events of a run. Its observe is safe to pass to Run.
type events struct {
	mu  sync.Mutex
	all []runtime.Event
}

func (e *events) observe(ev runtime.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, ev)
}

// of returns the events of kind seen so far.
func (e *events) of(kind runtime.EventKind) []runtime.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []runtime.Event
	for _, ev := range e.all {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

// accepted returns the admitted turn of a run that was accepted.
func (e *events) accepted(t *testing.T) runtime.Accepted {
	t.Helper()
	got := e.of(runtime.EventAccepted)
	if len(got) != 1 {
		t.Fatalf("accepted events = %d, want 1", len(got))
	}
	return *got[0].Accepted
}

// The tools an agent run is offered, in the order requests list them: every
// agent run gets the workspace tools; a delegated lead also gets delegation,
// and a durable root both that and attach_file.
var (
	agentTools = []string{"list", "read", "find", "grep", "code", "write", "edit", "shell", "report_feedback"}
	leadTools  = append(append([]string(nil), agentTools...), "delegate", "delegation_result")
	rootTools  = append(append([]string(nil), leadTools...), "attach_file")
)

// toolNames returns the names of the tools req offers, in order.
func toolNames(req wire.Request) []string {
	names := make([]string, len(req.Tools))
	for i, tool := range req.Tools {
		names[i] = tool.Name
	}
	return names
}

// operations returns the operations of rec as "tool:decision:outcome:effect".
func operations(rec runtime.RunRecord) []string {
	var out []string
	for _, e := range rec.Entries {
		if op := e.Operation; op != nil {
			out = append(out, op.Tool+":"+op.Decision+":"+op.Outcome+":"+op.Effect)
		}
	}
	return out
}

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// TestMain runs the command instead of the tests in a child process started
// by runChild, with the test seams set from its environment:
//
//   - CALLOSUM_TEST_BARRIER=name[#n]: SIGKILL the process the first (or
//     nth) time it reaches the named barrier (see runtime.Seams; "after-effect" is
//     right after a real tool handler returns).
//   - CALLOSUM_TEST_COUNT=path: append one line per real handler execution.
//   - CALLOSUM_TEST_INTERRUPT=n: the nth handler execution runs, then
//     interrupts the process and blocks until the run stops.
//   - CALLOSUM_TEST_FAULT=lock-after-effect: once the first handler
//     returns, another connection holds the database write lock, so the
//     confirmation commit fails.
//   - CALLOSUM_TEST_FAULT=lock-after-reply: once the first reply is
//     committed, another connection holds the write lock, so the first
//     intent commit fails.
//   - CALLOSUM_TEST_FAULT=lock-before-admission: at the first
//     "before-admission-commit", another connection holds the write lock,
//     so the admission commit fails.
//   - CALLOSUM_TEST_FAULT=lock-at=name#n: the same at the nth time any run
//     reaches the named barrier.
//   - CALLOSUM_TEST_STORE_WAIT=duration: bound each store write by it.
//   - CALLOSUM_TEST_GATE=name[#n]=path: the first (or nth) time the process
//     reaches the named barrier ("before-effect" is right before a real
//     tool handler runs), it opens the FIFO at path for reading and reads
//     until the test closes its end. Opening rendezvouses with the test
//     (see openGate).
//   - CALLOSUM_TEST_TREE_REQUESTS=n: the shared model request limit of a
//     delegation tree.
//
// Barriers are process-global and runs of a delegation tree reach them
// concurrently: name#n counts hits of every run.
func TestMain(m *testing.M) {
	if os.Getenv("CALLOSUM_TEST_CHILD") == "1" {
		installChildSeams()
		if os.Getenv("CALLOSUM_TEST_LOCAL_RUNTIME") == "1" {
			os.Exit(runWithSavedChat(os.Args[3:], os.Stdout, os.Stderr, standaloneChatCommand))
		}
		os.Exit(run(os.Args[3:], os.Stdout, os.Stderr))
	}
	os.Exit(runWithSessionDir(m))
}

// heldLock keeps the fault's write transaction open until the process exits.
var heldLock *sql.Tx

// nthBarrier parses name[#n].
func nthBarrier(s string) (string, int) {
	name, nth, found := strings.Cut(s, "#")
	want := 1
	if found {
		want, _ = strconv.Atoi(nth)
	}
	return name, want
}

func installChildSeams() {
	fault := os.Getenv("CALLOSUM_TEST_FAULT")
	name, want := nthBarrier(os.Getenv("CALLOSUM_TEST_BARRIER"))
	gateSpec, gatePath, _ := strings.Cut(os.Getenv("CALLOSUM_TEST_GATE"), "=")
	gateName, gateWant := nthBarrier(gateSpec)
	lockName, lockWant := "", 0
	switch {
	case fault == "lock-after-reply":
		lockName, lockWant = "after-reply", 1
	case fault == "lock-before-admission":
		lockName, lockWant = "before-admission-commit", 1
	case strings.HasPrefix(fault, "lock-at="):
		lockName, lockWant = nthBarrier(strings.TrimPrefix(fault, "lock-at="))
	}
	var mu sync.Mutex // runs of a delegation tree hit barriers concurrently
	counts := map[string]int{}
	seams.Barrier = func(at string) {
		mu.Lock()
		counts[at]++
		n := counts[at]
		if at == lockName && n == lockWant && heldLock == nil {
			heldLock = holdWriteLock()
		}
		mu.Unlock()
		if gateName != "" && at == gateName && n == gateWant {
			waitGate(gatePath)
		}
		if name != "" && at == name && n == want {
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {} // the kill is delivered before this returns; never continue
		}
	}
	if wait, err := time.ParseDuration(os.Getenv("CALLOSUM_TEST_STORE_WAIT")); err == nil {
		seams.StoreWait = wait
	}
	if n, err := strconv.Atoi(os.Getenv("CALLOSUM_TEST_TREE_REQUESTS")); err == nil {
		seams.TreeRequests = n
	}
	countPath := os.Getenv("CALLOSUM_TEST_COUNT")
	interrupt, _ := strconv.Atoi(os.Getenv("CALLOSUM_TEST_INTERRUPT"))
	var executions atomic.Int64
	seams.WrapCall = func(next runtime.ToolCall) runtime.ToolCall {
		return func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			execution := executions.Add(1)
			if countPath != "" {
				mu.Lock()
				appendLine(countPath, name)
				mu.Unlock()
			}
			seams.Barrier("before-effect")
			res, err := next(ctx, name, args)
			if fault == "lock-after-effect" {
				mu.Lock()
				if heldLock == nil {
					heldLock = holdWriteLock()
				}
				mu.Unlock()
			}
			seams.Barrier("after-effect")
			if execution == int64(interrupt) {
				if killErr := syscall.Kill(os.Getpid(), syscall.SIGINT); killErr != nil {
					panic(killErr)
				}
				<-ctx.Done()
				return "", ctx.Err()
			}
			return res, err
		}
	}
}

// waitGate blocks until the test opened the FIFO at path and closed it.
func waitGate(path string) {
	f, err := os.Open(path) //nolint:gosec // The test names its own FIFO.
	if err != nil {
		panic(err)
	}
	_, _ = io.Copy(io.Discard, f)
	_ = f.Close()
}

func appendLine(path, line string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // The test names its own count file.
	if err == nil {
		_, err = f.WriteString(line + "\n")
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		panic(err)
	}
}

// holdWriteLock opens a second connection to the history database and
// keeps its write transaction open. Other runs of a delegation tree may be
// committing when a barrier takes the lock, so it waits for their write as
// the store's own connections do instead of failing with SQLITE_BUSY.
func holdWriteLock() *sql.Tx {
	path := filepath.Join(os.Getenv("CALLOSUM_HOME"), "history.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		panic(err)
	}
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		panic(err)
	}
	return tx
}

// runtimeFixtureEnv embeds the runtime in the fixture process so a crash,
// interrupt or injected storage fault targets the owner, not a CLI client.
func runtimeFixtureEnv(env []string) []string {
	return append(append([]string(nil), env...), "CALLOSUM_TEST_LOCAL_RUNTIME=1")
}

// runChild runs the command in a new process in dir with only env set and
// returns its output and exit status.
func runChild(t *testing.T, dir string, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^$", "--"}, args...)...) //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append([]string{"CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0"}, env...)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("%v: %v", args, err)
		}
		code = exit.ExitCode()
	}
	return out.String(), diag.String(), code
}

// scripted is a loopback Soma gateway that answers request n with step(n).
// A reply starting with "error:" is a server error whose message is the rest.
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
	s := &scripted{t: t, step: step}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *scripted) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/v1/upstreams" {
		w.Header().Set("Soma-Protocol", "2")
		_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"fixture"}})
		return
	}
	if r.URL.Path == "/v1/info" {
		serveCatalog(w)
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
	writeFixtureLine(s.t, w, `{"stream":"work"}`)
	writeFixtureLine(s.t, w, `{"done":true,"message":`+reply+`}`)
}

func (s *scripted) requests() []wire.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wire.Request(nil), s.reqs...)
}

func (s *scripted) lastUpstream() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.upstreams) == 0 {
		return ""
	}
	return s.upstreams[len(s.upstreams)-1]
}

func (s *scripted) env() []string {
	return []string{"SOMA_URL=" + s.srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model"}
}

func (s *scripted) setenv(t *testing.T) {
	t.Helper()
	for _, kv := range s.env() {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
}

const (
	usagePresent = `,"usage":{"input":12,"output":3,"cacheRead":4,"cacheWrite":1}`
	usageZero    = `,"usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0}`
)

func callBlock(id, name, args string) string {
	return fmt.Sprintf(`{"type":"tool_call","callId":%q,"name":%q,"args":%s}`, id, name, args)
}

// calls is an assistant reply asking for tools; usage is "" or a usage field.
func calls(usage string, blocks ...string) string {
	return `{"role":"assistant","blocks":[` + strings.Join(blocks, ",") + `],"stopReason":"tool_calls"` + usage + `}`
}

func answer(text, usage string) string {
	return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"%s}`, text, usage)
}

func lastMessage(req wire.Request) soma.Message {
	return req.Messages[len(req.Messages)-1]
}

// revisionOf returns the revision of a read result.
func revisionOf(t *testing.T, msg soma.Message) string {
	t.Helper()
	var read struct{ Revision string }
	if len(msg.Blocks) == 0 || json.Unmarshal([]byte(msg.Blocks[0].Text), &read) != nil || read.Revision == "" {
		t.Errorf("no revision in %+v", msg)
	}
	return read.Revision
}

// field returns the value after the first key (such as "run=") in s.
func field(t *testing.T, s, key string) string {
	t.Helper()
	_, rest, ok := strings.Cut(s, key)
	if !ok {
		t.Fatalf("no %s in %q", key, s)
	}
	return strings.Fields(rest)[0]
}

// workLines runs `history RUN_ID` in a new process without SOMA_* settings.
func workLines(t *testing.T, dir, home string, args ...string) []string {
	t.Helper()
	out, diag, code := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, append([]string{"history"}, args...)...)
	if code != 0 {
		t.Fatalf("history %v: status %d: %s", args, code, diag)
	}
	return strings.Split(strings.TrimSuffix(out, "\n"), "\n")
}

// lineFor returns the only line starting with prefix and containing part.
func lineFor(t *testing.T, lines []string, prefix, part string) string {
	t.Helper()
	var found []string
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) && strings.Contains(l, part) {
			found = append(found, l)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one %q line with %q, got %q in\n%s", prefix, part, found, strings.Join(lines, "\n"))
	}
	return found[0]
}

func wantParts(t *testing.T, line string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(line, p) {
			t.Errorf("line %q lacks %q", line, p)
		}
	}
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// serveCatalog answers Soma's model catalog: test-model supports every
// reasoning effort and low-model only off and low.
func serveCatalog(w http.ResponseWriter) {
	w.Header().Set("Soma-Protocol", "2")
	_ = json.NewEncoder(w).Encode(wire.Info{Models: []somaconfig.ModelInfo{
		{ID: "test-model"}, {ID: "other-model"}, {ID: "low-model", Thinking: []string{"off", "low"}},
	}})
}

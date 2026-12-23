package main

import (
	"bytes"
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
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

const abortedNote = "[Callosum: this reply was aborted before it finished]"

// abortingGateway is a loopback Soma gateway. Its first stream sends the
// text "par", waits for the client's abort, then settles an aborted reply
// holding "partial" and an incomplete write call. Later streams answer "ok".
type abortingGateway struct {
	t      *testing.T
	srv    *httptest.Server
	aborts chan struct{}
	mu     sync.Mutex
	reqs   []wire.Request
}

func newAbortingGateway(t *testing.T) *abortingGateway {
	t.Helper()
	g := &abortingGateway{t: t, aborts: make(chan struct{}, 1)}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *abortingGateway) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Soma-Protocol", "2")
	if r.URL.Path == "/v1/abort" {
		w.WriteHeader(http.StatusNoContent)
		g.aborts <- struct{}{}
		return
	}
	var body wire.StreamRequest
	if r.URL.Path != "/v1/stream" || json.NewDecoder(r.Body).Decode(&body) != nil {
		g.t.Error("unexpected request")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	g.mu.Lock()
	n := len(g.reqs)
	g.reqs = append(g.reqs, body.Request)
	g.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-ndjson")
	writeFixtureLine(g.t, w, `{"stream":"s1"}`)
	if n > 0 {
		writeFixtureLine(g.t, w, `{"done":true,"message":`+answer("ok", "")+`}`)
		return
	}
	writeFixtureLine(g.t, w, `{"delta":{"kind":"text","text":"par"}}`)
	_ = http.NewResponseController(w).Flush()
	select {
	case <-g.aborts:
	case <-r.Context().Done():
		return
	}
	aborted := `{"role":"assistant","blocks":[{"type":"text","text":"partial"},` +
		callBlock("w1", "write", `{"path":"out.txt","content":"x"}`) + `],"stopReason":"aborted"}`
	writeFixtureLine(g.t, w, `{"done":true,"message":`+aborted+`,"error":{"kind":"other","message":"context canceled"}}`)
}

func (g *abortingGateway) requests() []wire.Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.reqs)
}

func (g *abortingGateway) env() []string {
	return []string{"SOMA_URL=" + g.srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model"}
}

// TestStoppedStreamingReplyContinues interrupts a retained run once part of
// the reply has streamed. A new process continues it: the partial text is
// sent marked aborted with the ending note, and the reply's incomplete call
// is neither run nor sent.
func TestStoppedStreamingReplyContinues(t *testing.T) {
	dir, home := workspace(t)
	count := filepath.Join(t.TempDir(), "count")
	g := newAbortingGateway(t)
	env := runtimeFixtureEnv(append(g.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$", "--", "--retain-context", "--timeout", "1m", "PROMPT-S") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append([]string{"CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0"}, env...)
	var diag bytes.Buffer
	cmd.Stderr = &diag
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	streamed := make([]byte, len("par"))
	if _, err = io.ReadFull(stdout, streamed); err != nil || string(streamed) != "par" {
		t.Fatalf("streamed %q: %v", streamed, err)
	}
	if err = cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(stdout)
	var exit *exec.ExitError
	if err = cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Fatalf("stopped run: %v, stdout %q, stderr %s", err, rest, diag.String())
	}
	conv, runID := field(t, diag.String(), "conversation="), field(t, diag.String(), "run=")
	wantParts(t, diag.String(), "outcome=cancelled partial=true")
	if lines := workLines(t, dir, home, runID); slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "call ") }) {
		t.Errorf("an aborted reply recorded calls:\n%s", strings.Join(lines, "\n"))
	}

	out, stderr, code := runChild(t, dir, env, "resume", conv, "next")
	if code != 0 || out != "ok" || strings.Contains(stderr, "recovered") {
		t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out, stderr)
	}
	reqs := g.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	wantMessages(t, reqs[1].Messages, []string{
		"user: PROMPT-S",
		"assistant: partial | " + abortedNote + " | " + endingNote("cancelled"),
		"user: next",
	})
	if n := countLines(t, count); n != 0 {
		t.Errorf("handler ran %d times, want 0", n)
	}
	if _, err := os.Stat("out.txt"); !os.IsNotExist(err) {
		t.Errorf("out.txt was written: %v", err)
	}
}

// TestContinuationTargetsWithoutARecord refuses to continue an ephemeral
// run and a conversation in a truncated store: nothing is sent, no run is
// accepted and the stored bytes are left alone.
func TestContinuationTargetsWithoutARecord(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	env := append(p.env(), "CALLOSUM_HOME="+home)

	_, diag, code := runChild(t, dir, env, "--ephemeral", "PROMPT-E")
	if code != 0 || strings.Contains(diag, "conversation=") {
		t.Fatalf("ephemeral: status %d stderr %q", code, diag)
	}
	ephemeralRun := field(t, diag, "run=")
	startSessionHost(t, dir, env)
	_, diag, code = runChild(t, dir, env, "resume", ephemeralRun, "next")
	if code != 1 || !strings.Contains(diag, "no conversation with that ID") || strings.Contains(diag, "run=") {
		t.Errorf("resume of an ephemeral run: status %d stderr %q", code, diag)
	}

	_, diag, code = runChild(t, dir, env, "PROMPT-T")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv := field(t, diag, "conversation=")
	db := filepath.Join(home, "history.db")
	info, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(db, info.Size()/2); err != nil {
		t.Fatal(err)
	}
	truncated, err := os.ReadFile(db) //nolint:gosec // The test's own temporary store.
	if err != nil {
		t.Fatal(err)
	}
	_, diag, code = runChild(t, dir, env, "resume", conv, "next")
	want := "cannot continue conversation " + conv + ": history: open: history database is unreadable"
	if code != 1 || !strings.Contains(diag, want) || !strings.Contains(diag, "nothing was sent") || strings.Contains(diag, "run=") {
		t.Errorf("resume from a truncated store: status %d stderr %q", code, diag)
	}
	if after, err := os.ReadFile(db); err != nil || !bytes.Equal(after, truncated) { //nolint:gosec // The test's own temporary store.
		t.Errorf("the truncated store was changed: %v", err)
	}
	if n := len(p.requests()); n != 2 {
		t.Errorf("requests = %d, want only the two prompts'", n)
	}
}

// TestIntentCommitFailureBlocksDispatch makes the first intent commit fail:
// the tool never runs, nothing further is sent, and reopening shows the
// call as not started.
func TestIntentCommitFailureBlocksDispatch(t *testing.T) {
	dir, home := workspace(t)
	count := filepath.Join(t.TempDir(), "count")
	p := newScripted(t, writer(callBlock("w1", "write", `{"path":"out.txt","content":"x"}`)))
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_FAULT=lock-after-reply", "CALLOSUM_TEST_STORE_WAIT=300ms"),
		"--timeout", "1m", "PROMPT-I")
	if code != 1 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
	wantParts(t, diag, "outcome=failed", "work history could not be saved; the tool was not run")
	if strings.Contains(diag, "phase=started") || strings.Contains(diag, "effect=unknown") {
		t.Errorf("the tool was reported started or unknown:\n%s", diag)
	}
	if n := len(p.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	if n := countLines(t, count); n != 0 {
		t.Errorf("handler ran %d times, want 0", n)
	}
	if _, err := os.Stat("out.txt"); !os.IsNotExist(err) {
		t.Errorf("out.txt was written: %v", err)
	}

	lines := workLines(t, dir, home, runID)
	wantParts(t, lineFor(t, lines, "call ", `call="w1"`), "state=not_started")
	_, diag, code = runChild(t, dir, env, "resume", conv, "next")
	if code != 0 {
		t.Fatalf("follow-up: status %d: %s", code, diag)
	}
	wantParts(t, diag, fmt.Sprintf("recovered earlier run %s in conversation %s as interrupted: confirmed 0, unknown 0, not started 1", runID, conv))
	if n := countLines(t, count); n != 0 {
		t.Errorf("handler ran %d times after the follow-up, want 0", n)
	}
}

// TestCorruptRetainedReplyFailsClosed corrupts the JSON of a retained
// reply: continuing its conversation is refused with the run and reason,
// nothing is sent or rewritten, and other conversations still work.
func TestCorruptRetainedReplyFailsClosed(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "note", "one\n")
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", callBlock("r1", "read", `{"path":"note"}`))
		}
		return answer("ok", "")
	})
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home))
	_, diag, code := runChild(t, dir, env, "--retain-context", "PROMPT-J")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE context_replies SET calls = '[{"position":'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	transcript, _, _ := runChild(t, dir, env, "resume", conv)

	_, diag, code = runChild(t, dir, env, "resume", conv, "next")
	want := "cannot continue conversation " + conv + ": earlier run " + runID + ": "
	if code != 1 || !strings.Contains(diag, want) || !strings.Contains(diag, "nothing was sent") || strings.Contains(diag, "run=") {
		t.Errorf("corrupt record: status %d stderr %q", code, diag)
	}
	if again, _, _ := runChild(t, dir, env, "resume", conv); again != transcript {
		t.Errorf("the refusal changed the conversation:\n%s", again)
	}
	if _, diag, code = runChild(t, dir, env, "unrelated"); code != 0 {
		t.Errorf("another conversation: status %d stderr %q", code, diag)
	}
	if n := len(p.requests()); n != 3 {
		t.Errorf("requests = %d, want the first run's two and the unrelated prompt's", n)
	}
}

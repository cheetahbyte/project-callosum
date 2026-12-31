package main

import (
	"bufio"
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// killed is the exit status runChild reports for a child that SIGKILLed
// itself at a barrier.
const killed = -1

// Fixed texts the model sees for earlier work, from the continuation plan.
const (
	summaryHeader  = "[Callosum record: tool arguments and results of this execution were not retained]"
	unknownWording = "this call started but how it ended was not recorded; it may have taken effect, verify before retrying"
	unknownResult  = "unknown: " + unknownWording
	notStarted     = "cancelled: this call never started"
)

func endingNote(outcome string) string {
	return "[Callosum: this execution ended " + outcome + " without a completed answer; nothing from it will run again]"
}

// describe renders a message for exact comparison: role, call blocks with
// their IDs, names and raw arguments, and text blocks joined by " | ".
func describe(m soma.Message) string {
	var parts []string
	for _, b := range m.Blocks {
		if b.Type == soma.BlockToolCall {
			parts = append(parts, fmt.Sprintf("call(%s %s %s)", b.CallID, b.Name, b.Args))
			continue
		}
		parts = append(parts, b.Text)
	}
	head := string(m.Role)
	if m.Role == soma.RoleTool {
		head = fmt.Sprintf("tool[%s %s error=%t]", m.CallID, m.ToolName, m.IsError)
	}
	return head + ": " + strings.Join(parts, " | ")
}

func describeAll(msgs []soma.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = describe(m)
	}
	return out
}

func wantMessages(t *testing.T, got []soma.Message, want []string) {
	t.Helper()
	if g := describeAll(got); !slices.Equal(g, want) {
		t.Errorf("messages\n%s\nwant\n%s", strings.Join(g, "\n"), strings.Join(want, "\n"))
	}
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // The test's own count file.
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(b, []byte("\n"))
}

// dataContains reports whether any file under the data directory holds s.
func dataContains(t *testing.T, home, s string) bool {
	t.Helper()
	found := false
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		b, err := os.ReadFile(path) //nolint:gosec // Reads files under the test's own temporary data directory.
		found = found || bytes.Contains(b, []byte(s))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// tablesWith lists the tables of the history database holding s anywhere.
func tablesWith(t *testing.T, home, s string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "history.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var out []string
	for _, table := range tableNames(t, db) {
		if tableContains(t, db, table, s) {
			out = append(out, table)
		}
	}
	return out
}

func tableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return tables
}

// writer answers a fresh prompt with the given tool calls, a tool result
// with "done" and the follow-up "next" with "ok".
func writer(blocks ...string) func(int, wire.Request) string {
	return func(_ int, req wire.Request) string {
		last := lastMessage(req)
		switch {
		case last.Role == soma.RoleUser && last.Text() == "next":
			return answer("ok", "")
		case last.Role == soma.RoleUser:
			return calls("", blocks...)
		}
		return answer("done", "")
	}
}

// TestBarrierSweep kills a durable run with one write call at each barrier,
// then reopens the store: inspection is read-only and sends nothing, the
// next durable prompt reports the recovery and sends the earlier exchange as
// a summary with markers, and no tool runs again.
func TestBarrierSweep(t *testing.T) {
	const args = "ARGS-SENTINEL-9q"
	write := callBlock("w1", "write", `{"path":"out.txt","content":"`+args+`"}`)
	confirmed := `- tool=write state=confirmed changed "out.txt"`
	unknown := "- tool=write state=unknown: " + unknownWording
	for _, tc := range []struct {
		barrier              string
		requests, executions int    // in the killed run
		disposition          string // recorded on reopen; "" when the run finished
		counts               string
		call                 string // the call's derived state, or "" without a reply
		reply                string // the summary the follow-up sends for the killed run
	}{
		{"after-input", 0, 0, "interrupted", "confirmed 0, unknown 0, not started 0", "", endingNote("interrupted")},
		{"after-reply", 1, 0, "interrupted", "confirmed 0, unknown 0, not started 1", "not_started",
			summaryHeader + "\n- tool=write state=not_started | " + endingNote("interrupted")},
		{"after-intent", 1, 0, "interrupted", "confirmed 0, unknown 1, not started 0", "unknown", summaryHeader + "\n" + unknown + " | " + endingNote("interrupted")},
		{"after-effect", 1, 1, "interrupted", "confirmed 0, unknown 1, not started 0", "unknown", summaryHeader + "\n" + unknown + " | " + endingNote("interrupted")},
		{"after-confirmation", 1, 1, "interrupted", "confirmed 1, unknown 0, not started 0", "confirmed", summaryHeader + "\n" + confirmed + " | " + endingNote("interrupted")},
		{"stopping", 1, 1, "stopped", "confirmed 0, unknown 1, not started 0", "unknown", summaryHeader + "\n" + unknown + " | " + endingNote("stopped")},
		{"after-terminal", 2, 1, "", "", "confirmed", summaryHeader + "\n" + confirmed + "\n\ndone"},
	} {
		t.Run(tc.barrier, func(t *testing.T) {
			dir, home := workspace(t)
			count := filepath.Join(t.TempDir(), "count")
			p := newScripted(t, writer(write))
			env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))
			first := slices.Concat(env, []string{"CALLOSUM_TEST_BARRIER=" + tc.barrier})
			if tc.barrier == "stopping" {
				first = append(first, "CALLOSUM_TEST_INTERRUPT=1")
			}
			_, diag, code := runChild(t, dir, first, "--timeout", "5s", "PROMPT-1")
			if code != killed {
				t.Fatalf("child exited %d, want killed: %s", code, diag)
			}
			conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
			if n := len(p.requests()); n != tc.requests {
				t.Fatalf("killed run sent %d requests, want %d", n, tc.requests)
			}
			if n := countLines(t, count); n != tc.executions {
				t.Fatalf("handler ran %d times, want %d", n, tc.executions)
			}

			// Inspection and listing are read-only and contact nobody.
			before := workLines(t, dir, home, runID)
			if again := workLines(t, dir, home, runID); !slices.Equal(before, again) {
				t.Errorf("inspection changed:\n%s\n%s", strings.Join(before, "\n"), strings.Join(again, "\n"))
			}
			if tc.disposition != "" {
				lineFor(t, before, "recovery none: not yet recorded", "")
				wantParts(t, before[0], "live=false", fmt.Sprintf("cancel_accepted=%t", tc.barrier == "stopping"))
			}
			if tc.call != "" {
				wantParts(t, lineFor(t, before, "call ", `call="w1"`), "tool=write state="+tc.call)
			}
			for _, args := range [][]string{{"resume"}, {"resume", conv}} {
				if _, listed, status := runChild(t, dir, env, args...); status != 0 {
					t.Fatalf("%v: status %d: %s", args, status, listed)
				}
			}
			if n := len(p.requests()); n != tc.requests {
				t.Fatalf("inspection sent %d requests", n-tc.requests)
			}

			out, diag, code := runChild(t, dir, env, "resume", conv, "next")
			if code != 0 || out != "ok" {
				t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out, diag)
			}
			report := fmt.Sprintf("callosum: recovered earlier run %s in conversation %s as %s: %s; nothing was resumed", runID, conv, tc.disposition, tc.counts)
			if (tc.disposition != "") != strings.Contains(diag, report) || (tc.disposition == "") == strings.Contains(diag, "recovered") {
				t.Errorf("recovery report missing or unexpected, want %q in:\n%s", report, diag)
			}
			if !strings.Contains(diag, "follows="+runID) {
				t.Errorf("follow-up is not linked to %s:\n%s", runID, diag)
			}
			reqs := p.requests()
			if len(reqs) != tc.requests+1 {
				t.Fatalf("follow-up sent %d requests, want 1", len(reqs)-tc.requests)
			}
			last := reqs[len(reqs)-1]
			wantMessages(t, last.Messages, []string{"user: PROMPT-1", "assistant: " + tc.reply, "user: next"})
			// The continuation is an agent run with every tool again.
			wantTools(t, last, durableTools...)
			if n := countLines(t, count); n != tc.executions {
				t.Errorf("handler ran %d times after the follow-up, want %d", n, tc.executions)
			}
			if _, err := os.Stat("out.txt"); os.IsNotExist(err) == (tc.executions == 1) {
				t.Errorf("out.txt exists=%t, want %t", err == nil, tc.executions == 1)
			}
			if dataContains(t, home, args) {
				t.Error("tool arguments of a run without retention reached the data directory")
			}

			after := workLines(t, dir, home, runID)
			if tc.disposition != "" {
				lineFor(t, after, "recovery disposition="+tc.disposition, "")
				if after[len(after)-1] != "outcome "+tc.disposition {
					t.Errorf("outcome line %q", after[len(after)-1])
				}
			} else if after[len(after)-1] != "outcome completed" {
				t.Errorf("finished run changed: %q", after[len(after)-1])
			}
		})
	}
}

func TestBarrierBeforeInputLeavesNoRun(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_BARRIER=before-input"), "--timeout", "5s", "PROMPT-1")
	if code != killed || strings.Contains(diag, "conversation=") {
		t.Fatalf("status %d stderr %q", code, diag)
	}
	out, diag, code := runChild(t, dir, env, "resume")
	if code != 0 || out != "" || !strings.Contains(diag, "No saved conversations") {
		t.Fatalf("listing: status %d stdout %q stderr %q", code, out, diag)
	}
	if _, diag, code = runChild(t, dir, env, "fresh"); code != 0 || strings.Contains(diag, "recovered") {
		t.Fatalf("next prompt: status %d stderr %q", code, diag)
	}
	if n := len(p.requests()); n != 1 {
		t.Errorf("provider requests = %d, want only the fresh prompt's", n)
	}
}

// TestRetainedIncompleteBatch kills a retained run after the first of three
// calls is confirmed. The follow-up replays the exact reply and real result
// and marks the two calls that never started; payloads live only in the
// context tables.
func TestRetainedIncompleteBatch(t *testing.T) {
	const (
		content = "A-CONTENT-SENTINEL-1x"
		argB    = "B-ARG-SENTINEL-2y"
		argC    = "C-ARG-SENTINEL-3z"
	)
	dir, home := workspace(t)
	writeFile(t, "a.txt", content+"\n")
	count := filepath.Join(t.TempDir(), "count")
	read := callBlock("r1", "read", `{"path":"a.txt"}`)
	wb := callBlock("w2", "write", `{"path":"b.txt","content":"`+argB+`"}`)
	wc := callBlock("w3", "write", `{"path":"c.txt","content":"`+argC+`"}`)
	p := newScripted(t, writer(read, wb, wc))
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_BARRIER=after-confirmation"), "--retain-context", "--timeout", "5s", "PROMPT-2")
	if code != killed {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")

	lines := workLines(t, dir, home, runID)
	wantParts(t, lines[0], "retained=true")
	wantParts(t, lineFor(t, lines, "call ", `call="r1"`), "position=0 ", "tool=read state=confirmed operation=")
	wantParts(t, lineFor(t, lines, "call ", `call="w2"`), "position=1 ", "tool=write state=not_started")
	wantParts(t, lineFor(t, lines, "call ", `call="w3"`), "position=2 ", "tool=write state=not_started")

	out, diag, code := runChild(t, dir, env, "resume", conv, "next")
	if code != 0 || out != "ok" {
		t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out, diag)
	}
	wantParts(t, diag, fmt.Sprintf("recovered earlier run %s in conversation %s as interrupted: confirmed 1, unknown 0, not started 2", runID, conv),
		"call 1 tool=write not started: it will not be started", "call 2 tool=write not started")
	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	msgs := reqs[1].Messages
	if len(msgs) != 7 {
		t.Fatalf("follow-up messages:\n%s", strings.Join(describeAll(msgs), "\n"))
	}
	// The read result is the exact text the model would have been sent.
	if r := msgs[2]; r.Role != soma.RoleTool || r.CallID != "r1" || r.IsError || !strings.Contains(r.Text(), content) {
		t.Errorf("read result %s", describe(r))
	}
	wantMessages(t, append(msgs[:2:2], msgs[3:]...), []string{
		"user: PROMPT-2",
		`assistant: call(r1 read {"path":"a.txt"}) | call(w2 write {"path":"b.txt","content":"` + argB + `"}) | call(w3 write {"path":"c.txt","content":"` + argC + `"})`,
		"tool[w2 write error=true]: " + notStarted,
		"tool[w3 write error=true]: " + notStarted,
		"assistant: " + endingNote("interrupted"),
		"user: next",
	})
	if n := countLines(t, count); n != 1 {
		t.Errorf("handler ran %d times, want only the read", n)
	}
	for _, name := range []string{"b.txt", "c.txt"} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("%s was written: %v", name, err)
		}
	}
	for s, want := range map[string][]string{argB: {"context_replies"}, argC: {"context_replies"}, content: {"context_results"}} {
		if got := tablesWith(t, home, s); !slices.Equal(got, want) {
			t.Errorf("%s is stored in %v, want %v", s, got, want)
		}
	}
}

// TestRetainedContinuationMatchesBaseline continues a completed retained
// run with a read and an edit from a new process: the rebuilt exchange is
// exactly what the model saw in the original run.
func TestRetainedContinuationMatchesBaseline(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "note", "one\n")
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("look", "read", `{"path":"note"}`))
		case 1:
			args := fmt.Sprintf(`{"path":"note","revision":%q,"old":"one","new":"two"}`, revisionOf(t, lastMessage(req)))
			return calls("", callBlock("change", "edit", args))
		case 2:
			return answer("edited", "")
		}
		return answer("ok", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	_, diag, code := runChild(t, dir, env, "--retain-context", "--timeout", "5s", "PROMPT-3")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv := field(t, diag, "conversation=")
	out, diag, code := runChild(t, dir, env, "resume", conv, "next")
	if code != 0 || out != "ok" {
		t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out, diag)
	}
	reqs := p.requests()
	baseline := describeAll(reqs[2].Messages) // prompt, two replies and their results
	wantMessages(t, reqs[3].Messages, slices.Concat(baseline, []string{"assistant: edited", "user: next"}))
}

// TestStoppedMidBatch stops a retained run while the second of three calls
// runs: the first is confirmed, the second unknown, the third never started.
func TestStoppedMidBatch(t *testing.T) {
	dir, home := workspace(t)
	count := filepath.Join(t.TempDir(), "count")
	p := newScripted(t, writer(
		callBlock("x", "write", `{"path":"x.txt","content":"x"}`),
		callBlock("y", "write", `{"path":"y.txt","content":"y"}`),
		callBlock("z", "write", `{"path":"z.txt","content":"z"}`)))
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_INTERRUPT=2"), "--retain-context", "--timeout", "5s", "PROMPT-4")
	if code != 130 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
	lines := workLines(t, dir, home, runID)
	wantParts(t, lines[0], "state=cancelled ", "cancel_accepted=true")
	wantParts(t, lineFor(t, lines, "call ", `call="x"`), "state=confirmed")
	wantParts(t, lineFor(t, lines, "call ", `call="y"`), "state=unknown")
	wantParts(t, lineFor(t, lines, "call ", `call="z"`), "state=not_started")

	out, diag, code := runChild(t, dir, env, "resume", conv, "next")
	if code != 0 || out != "ok" || strings.Contains(diag, "recovered") {
		t.Fatalf("follow-up: status %d stdout %q stderr %q", code, out, diag)
	}
	msgs := p.requests()[1].Messages
	if len(msgs) != 7 {
		t.Fatalf("follow-up messages:\n%s", strings.Join(describeAll(msgs), "\n"))
	}
	if r := msgs[2]; r.CallID != "x" || r.IsError || !strings.Contains(r.Text(), `"path":"x.txt"`) {
		t.Errorf("confirmed result %s", describe(r))
	}
	wantMessages(t, msgs[3:], []string{
		"tool[y write error=true]: " + unknownResult,
		"tool[z write error=true]: " + notStarted,
		"assistant: " + endingNote("cancelled"),
		"user: next",
	})
	if n := countLines(t, count); n != 2 {
		t.Errorf("handler ran %d times, want 2", n)
	}
	if _, err := os.Stat("z.txt"); !os.IsNotExist(err) {
		t.Errorf("z.txt was written: %v", err)
	}
}

// startChild starts the command in a new process and returns it with a
// channel of its diagnostic lines.
func startChild(t *testing.T, dir string, env []string, args ...string) (*exec.Cmd, <-chan string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^$", "--"}, args...)...) //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append([]string{"CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0"}, env...)
	cmd.Stdout = io.Discard
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			lines <- s.Text()
		}
	}()
	return cmd, lines
}

// TestLiveRunIsNotRecovered blocks a run in its model request: another
// process, prompting in another directory with the same history, sees it
// live and does not recover it, and a message to its conversation becomes
// a separate follow-up instead of a continuation.
func TestLiveRunIsNotRecovered(t *testing.T) {
	dir, home := workspace(t)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock) // before the server closes, so a failure cannot hang it
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			close(started)
			<-release
			return answer("late", "")
		}
		return answer("ok", "")
	})
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home))
	cmd, lines := startChild(t, dir, env, "--timeout", "1m", "PROMPT-5")
	var conv, runID string
	for line := range lines {
		if strings.HasPrefix(line, "conversation=") {
			conv, runID = field(t, line, "conversation="), field(t, line, "run=")
			break
		}
	}
	<-started

	wantParts(t, workLines(t, dir, home, runID)[0], "live=true")
	lineFor(t, workLines(t, dir, home, runID), "recovery none: the run is live", "")
	// Recovery sweeps the whole history; the live run holds this directory.
	_, diag, code := runChild(t, t.TempDir(), env, "other conversation")
	if code != 0 || strings.Contains(diag, "recovered") {
		t.Errorf("second prompt: status %d stderr %q", code, diag)
	}
	_, diag, code = runChild(t, dir, env, "resume", conv, "next")
	if code != 0 || !strings.Contains(diag, "side_of="+runID+" side_kind=follow_up") || strings.Contains(diag, "recovered") {
		t.Errorf("resume of a live conversation: status %d stderr %q", code, diag)
	}
	if n := len(p.requests()); n != 3 {
		t.Errorf("requests = %d, want the blocked one, the other conversation's and the follow-up", n)
	}

	unblock()
	for range lines {
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("blocked run: %v", err)
	}
	final := workLines(t, dir, home, runID)
	wantParts(t, final[0], "state=completed ", "live=false")
	if final[len(final)-1] != "outcome completed" {
		t.Errorf("outcome line %q", final[len(final)-1])
	}
}

// TestConfirmationCommitFailureStopsTheRun makes the confirmation commit of
// a written file fail: the operation is reported unknown live, nothing else
// is sent or run, and reopening classifies it as unknown.
func TestConfirmationCommitFailureStopsTheRun(t *testing.T) {
	dir, home := workspace(t)
	count := filepath.Join(t.TempDir(), "count")
	p := newScripted(t, writer(
		callBlock("w1", "write", `{"path":"one.txt","content":"1"}`),
		callBlock("w2", "write", `{"path":"two.txt","content":"2"}`)))
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_FAULT=lock-after-effect", "CALLOSUM_TEST_STORE_WAIT=300ms"),
		"--timeout", "1m", "PROMPT-6")
	if code != 1 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
	op := field(t, diag, "operation=")
	wantParts(t, diag, "operation="+op+" tool=write effect=unknown: confirmation could not be saved; it may have taken effect",
		"outcome=failed", "store: work history could not be saved")
	if n := len(p.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	if n := countLines(t, count); n != 1 {
		t.Errorf("handler ran %d times, want 1", n)
	}

	lines := workLines(t, dir, home, runID)
	wantParts(t, lines[0], `state="incomplete record" `)
	wantParts(t, lineFor(t, lines, "call ", `call="w1"`), "state=unknown operation="+op)
	wantParts(t, lineFor(t, lines, "call ", `call="w2"`), "state=not_started")
	_, diag, code = runChild(t, dir, env, "resume", conv, "next")
	if code != 0 {
		t.Fatalf("follow-up: status %d: %s", code, diag)
	}
	wantParts(t, diag, fmt.Sprintf("recovered earlier run %s in conversation %s as interrupted: confirmed 0, unknown 1, not started 1", runID, conv),
		"operation "+op+" effect=unknown: it may have taken effect; it will not be retried")
	if n := countLines(t, count); n != 1 {
		t.Errorf("handler ran %d times after the follow-up, want 1", n)
	}
}

func TestRequestIDDeduplicates(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home))
	_, diag, code := runChild(t, dir, env, "--request-id", "req-1", "PROMPT-7")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
	lineFor(t, workLines(t, dir, home, runID), "run ", `request_id="req-1"`)

	out, diag, code := runChild(t, dir, env, "--request-id", "req-1", "PROMPT-7")
	want := fmt.Sprintf("request ID was already accepted as run %s in conversation %s (outcome completed); nothing was sent", runID, conv)
	if code != 0 || out != "" || !strings.Contains(diag, want) || strings.Contains(diag, "conversation=") {
		t.Errorf("resend: status %d stdout %q stderr %q", code, out, diag)
	}
	if _, diag, code = runChild(t, dir, env, "--request-id", "req-1", "other prompt"); code != 1 || !strings.Contains(diag, "already used for other input") {
		t.Errorf("reuse for other input: status %d stderr %q", code, diag)
	}
	list, _, _ := runChild(t, dir, env, "resume")
	if strings.Count(list, "\n") != 1 || len(p.requests()) != 1 {
		t.Errorf("list %q, requests %d; want one run", list, len(p.requests()))
	}

	// A resent request whose run did not complete exits 1.
	_, diag, code = runChild(t, dir, append(env, "CALLOSUM_TEST_BARRIER=after-input"), "--request-id", "req-2", "resume", conv, "next")
	if code != killed {
		t.Fatalf("status %d: %s", code, diag)
	}
	second := field(t, diag, "run=")
	_, diag, code = runChild(t, dir, env, "--request-id", "req-2", "resume", conv, "next")
	if code != 1 || !strings.Contains(diag, "already accepted as run "+second) || len(p.requests()) != 1 {
		t.Errorf("resend of an interrupted run: status %d stderr %q requests %d", code, diag, len(p.requests()))
	}
}

func TestContinuationRefusals(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	_, diag, code := runChild(t, dir, env, strings.Repeat("long prompt ", 10))
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")
	transcript := func() string {
		out, _, _ := runChild(t, dir, env, "resume", conv)
		return out
	}
	initial := transcript()

	for _, tc := range []struct {
		name string
		env  []string
		args []string
		want string
	}{
		{"context over the cap", env, []string{"--max-context-bytes", "50", "resume", conv, "next"},
			"over the context limit of 50 bytes; start a new conversation, or raise --max-context-bytes (at most 4194304); " +
				"see what each turn takes with: callosum resume --context " + conv + "; or carry its prompts, tool record and latest answer " +
				"into a new conversation with: callosum handoff " + conv + ` "prompt"; nothing was sent`},
		{"other endpoint", runtimeFixtureEnv(append(slices.Clone(env), "SOMA_URL="+p.srv.URL+"/other")), []string{"resume", conv, "next"}, "different endpoint"},
		{"unknown conversation", env, []string{"resume", "abcdef12", "next"}, "no conversation with that ID"},
	} {
		_, refused, status := runChild(t, dir, tc.env, tc.args...)
		if status != 1 || !strings.Contains(refused, tc.want) || strings.Contains(refused, "run=") {
			t.Errorf("%s: status %d stderr %q", tc.name, status, refused)
		}
	}
	if n := len(p.requests()); n != 1 {
		t.Errorf("refusals sent %d requests", n-1)
	}
	if got := transcript(); got != initial {
		t.Errorf("refusals changed the conversation:\n%s", got)
	}

	// A run written in a newer record format fails closed for its
	// conversation only.
	setFormat(t, home, runID, 2)
	_, diag, code = runChild(t, dir, env, "resume", conv, "next")
	if code != 1 || !strings.Contains(diag, "cannot continue conversation "+conv+": earlier run "+runID+": record format 2 is newer") {
		t.Errorf("newer format: status %d stderr %q", code, diag)
	}
	if _, diag, code = runChild(t, dir, env, "unrelated"); code != 0 {
		t.Errorf("another conversation: status %d stderr %q", code, diag)
	}
	if n := len(p.requests()); n != 2 {
		t.Errorf("requests = %d, want the unrelated prompt only", n-1)
	}
}

// setFormat rewrites a run's record format, as a newer callosum would.
func setFormat(t *testing.T, home, runID string, format int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), `UPDATE work_runs SET format = ? WHERE run_id = ?`, format, runID); err != nil {
		t.Fatal(err)
	}
}

// TestRecoveryReportsUnreadableRun shows a fail-closed run on the next
// durable prompt without stopping the sweep.
func TestRecoveryReportsUnreadableRun(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_BARRIER=after-input"), "PROMPT-8")
	if code != killed {
		t.Fatalf("status %d: %s", code, diag)
	}
	runID := field(t, diag, "run=")
	setFormat(t, home, runID, 2)
	_, diag, code = runChild(t, dir, env, "fresh")
	if code != 0 || !strings.Contains(diag, "callosum: cannot recover earlier run "+runID+": record format 2 is newer") {
		t.Errorf("status %d stderr %q", code, diag)
	}
}

// TestContinuationIsAnAgentRun continues a conversation without any flag:
// the continuation is offered every tool, its write takes effect and its
// history records tools=agent and no grant.
func TestContinuationIsAnAgentRun(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(_ int, req wire.Request) string {
		last := lastMessage(req)
		switch {
		case last.Role == soma.RoleUser && last.Text() == "write it":
			return calls("", callBlock("w1", "write", `{"path":"cont.txt","content":"continued"}`))
		case last.Role == soma.RoleTool:
			return answer("written", "")
		}
		return answer("ok", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	_, diag, code := runChild(t, dir, env, "PROMPT-9")
	if code != 0 {
		t.Fatalf("status %d: %s", code, diag)
	}
	conv, first := field(t, diag, "conversation="), field(t, diag, "run=")
	out, diag, code := runChild(t, dir, env, "resume", conv, "write it")
	if code != 0 || out != "written" {
		t.Fatalf("continuation: status %d stdout %q: %s", code, out, diag)
	}
	for _, r := range p.requests() {
		wantTools(t, r, durableTools...)
	}
	if got, err := os.ReadFile("cont.txt"); err != nil || string(got) != "continued" {
		t.Errorf("cont.txt = %q, %v", got, err)
	}
	lines := workLines(t, dir, home, field(t, diag, "run="))
	wantParts(t, lines[0], "follows="+first, "tools=agent")
	wantParts(t, lineFor(t, lines, "operation ", `call="w1"`), "tool=write decision=allowed outcome=ok effect=confirmed")
	for _, l := range lines {
		if strings.Contains(l, "grant") {
			t.Errorf("the continuation records a grant: %q", l)
		}
	}
}

func TestEphemeralKillLeavesNoRecord(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, writer(callBlock("w1", "write", `{"path":"out.txt","content":"kept"}`)))
	env := append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_BARRIER=after-effect")
	if _, diag, code := runChild(t, dir, env, "--ephemeral", "--timeout", "5s", "write"); code != killed {
		t.Fatalf("status %d: %s", code, diag)
	}
	if got, err := os.ReadFile("out.txt"); err != nil || string(got) != "kept" {
		t.Errorf("file %q, %v", got, err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("an ephemeral run touched the data directory: %v", err)
	}
}

package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const steeredResult = "not started: the user steered this work before the call started"

// steeringText is how the model sees steering ID with text.
func steeringText(id, text string) string {
	return "[Callosum steering " + id + " from the user; it revises the objective of this work]\n" + text
}

// gate holds a provider request until it is opened.
type gate struct {
	arrived, release chan struct{}
	once, openOnce   sync.Once
}

func newGate() *gate { return &gate{arrived: make(chan struct{}), release: make(chan struct{})} }

func (g *gate) hold() {
	g.once.Do(func() { close(g.arrived) })
	<-g.release
}

func (g *gate) open() { g.openOnce.Do(func() { close(g.release) }) }

// gatedScripted starts a scripted provider whose gate opens before it
// closes, so no handler stays blocked.
func gatedScripted(t *testing.T, g *gate, step func(n int, req wire.Request) string) *scripted {
	t.Helper()
	p := newScripted(t, step)
	t.Cleanup(g.open)
	return p
}

// steerCmd runs the command without Soma settings: steer needs none.
func steerCmd(t *testing.T, dir, home string, args ...string) (string, int) {
	t.Helper()
	_, diag, code := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, args...)
	return diag, code
}

// steerOK steers run and returns the steering ID and the report.
func steerOK(t *testing.T, dir, home string, args ...string) (string, string) {
	t.Helper()
	diag, code := steerCmd(t, dir, home, args...)
	if code != 0 {
		t.Fatalf("%v: status %d:\n%s", args, code, diag)
	}
	return field(t, diag, "steering="), diag
}

// mkfifo makes a FIFO for CALLOSUM_TEST_GATE.
func mkfifo(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gate")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// openGate opens the FIFO for writing, which returns once c reached its
// gate and opened the other end. c stays there until the result is closed.
func openGate(t *testing.T, c *child, path string) *os.File {
	t.Helper()
	opened := make(chan *os.File, 1)
	go func() {
		f, err := os.OpenFile(path, os.O_WRONLY, 0) //nolint:gosec // The test's own FIFO.
		if err != nil {
			t.Error(err)
		}
		opened <- f
	}()
	select {
	case f := <-opened:
		if f == nil {
			t.FailNow()
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	case <-c.done:
		t.Fatalf("process exited before its gate:\n%s", c.stderr())
	}
	return nil
}

// secondRequest returns the ID of request number 2 in history lines.
func secondRequest(t *testing.T, lines []string) string {
	t.Helper()
	return field(t, lineFor(t, lines, "request ", " number=2 "), "request ")
}

// steeringCount counts the steering rows in the history database.
func steeringCount(t *testing.T, home string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "history.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM steering").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestFollowUpDuringLiveWork sends a message to a conversation whose
// retained agent run is blocked in request 2 after reading a secret:
// it is answered at once as a separate follow-up from a snapshot holding
// the objective and tool metadata but neither the secret nor the tool
// arguments, with no tools; the primary then completes without seeing it.
func TestFollowUpDuringLiveWork(t *testing.T) {
	dir, home := workspace(t)
	const secret, question, said = "SECRET-MARKER-7", "how is it going?", "REPLY-MARKER-9"
	writeFile(t, "secret.txt", secret+"\n")
	g := newGate()
	p := gatedScripted(t, g, func(_ int, req wire.Request) string {
		last := lastMessage(req)
		switch {
		case strings.Contains(last.Text(), question):
			return answer("it is reading", "")
		case last.Text() == primaryTask:
			return `{"role":"assistant","blocks":[{"type":"text","text":"` + said + `"},` + callBlock("r1", "read", `{"path":"secret.txt"}`) + `],"stopReason":"tool_calls"}`
		case last.Role == soma.RoleTool:
			g.hold()
			return answer("primary done", "")
		}
		return answer("other", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)

	primary := spawn(t, dir, env, "--retain-context", "--request-id", "primary-1", primaryTask)
	line := primary.await(t, "conversation=")
	conv, run := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived)

	for _, flags := range [][]string{{"--retain-context"}, {"--max-requests", "10"}, {"--max-calls", "10"}, {"--skill", "tidy"}, {"--mcp-server", filepath.Join(dir, "unread-definition.json")}} {
		_, diag, code := runChild(t, dir, env, append(flags, "resume", conv, question)...)
		if code != 1 || !strings.Contains(diag, "so this message is a follow-up, which is text-only and retains nothing: drop the limit, --retain-context, --skill and --mcp-server flags") ||
			!strings.Contains(diag, "nothing was sent") || !strings.Contains(diag, "callosum steer "+run) {
			t.Errorf("%v while live: status %d:\n%s", flags, code, diag)
		}
	}
	_, refused, status := runChild(t, dir, env, "--upstream", "selected", "resume", conv, question)
	if status != 1 || !strings.Contains(refused, "wait for it to finish") || !strings.Contains(refused, "nothing was sent") {
		t.Errorf("selecting a target while live: status %d:\n%s", status, refused)
	}
	if n := len(requestsWith(p.requests(), question)); n != 0 {
		t.Fatalf("refused follow-ups sent %d requests", n)
	}

	out, diag, code := runChild(t, dir, env, "--request-id", "follow-1", "resume", conv[:8], question)
	if code != 0 || out != "it is reading" {
		t.Fatalf("follow-up: status %d stdout %q:\n%s", code, out, diag)
	}
	followConv, followRun := field(t, diag, "conversation="), field(t, diag, "run=")
	wantParts(t, diag, "side_of="+run+" side_kind=follow_up", "that run is unchanged", "callosum steer "+run)
	if followConv == conv {
		t.Fatalf("follow-up continued the primary's conversation:\n%s", diag)
	}
	asked := requestsWith(p.requests(), question)
	if len(asked) != 1 || len(asked[0].Tools) != 0 || len(asked[0].Messages) != 1 {
		t.Fatalf("follow-up requests = %+v", asked)
	}
	msg := asked[0].Messages[0]
	if len(msg.Blocks) != 2 || msg.Blocks[1].Text != question {
		t.Fatalf("follow-up message = %s", describe(msg))
	}
	snapshot := msg.Blocks[0].Text
	wantParts(t, snapshot, "objective: "+primaryTask, "requests sent: 2", "- operation tool=read decision=allowed outcome=ok effect=none")
	if strings.Contains(snapshot, secret) || strings.Contains(snapshot, "secret.txt") || strings.Contains(snapshot, said) {
		t.Errorf("snapshot holds tool payloads or reply text:\n%s", snapshot)
	}
	side := workLines(t, dir, home, followRun)
	wantParts(t, side[0], "side_of="+run, "side_kind=follow_up", fmt.Sprintf("snapshot_bytes=%d", len(snapshot)))
	wantParts(t, side[0], "tools=none")
	for _, l := range side {
		if strings.Contains(l, "grant") {
			t.Errorf("follow-up history records a grant: %q", l)
		}
	}
	wantParts(t, workLines(t, dir, home, run)[0], "live=true", "side_kind=none", "snapshot_bytes=none")

	g.open()
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != said+"primary done" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
	if n := len(requestsWith(p.requests(), question)); n != 1 {
		t.Errorf("the question reached %d requests, want only its own", n)
	}
	transcript, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume", conv)
	if strings.Contains(transcript, question) || strings.Contains(transcript, "it is reading") {
		t.Errorf("primary transcript holds the follow-up:\n%s", transcript)
	}

	// Resending after the primary finished, when the same message would
	// continue the conversation, reports the follow-up and sends nothing.
	sent := len(p.requests())
	_, diag, code = runChild(t, dir, env, "--request-id", "follow-1", "resume", conv, question)
	if code != 0 || !strings.Contains(diag, "already accepted as run "+followRun) || len(p.requests()) != sent {
		t.Errorf("resend: status %d, %d requests:\n%s", code, len(p.requests())-sent, diag)
	}

	// Continuing the follow-up conversation sends the same snapshot again.
	if _, diag, code = runChild(t, dir, env, "resume", followConv, "and now?"); code != 0 {
		t.Fatalf("continue follow-up: status %d:\n%s", code, diag)
	}
	again := lastRequest(t, p).Messages
	if len(again) != 3 || describe(again[0]) != describe(msg) || again[2].Text() != "and now?" {
		t.Errorf("continued follow-up context:\n%s", strings.Join(describeAll(again), "\n"))
	}
}

func lastRequest(t *testing.T, p *scripted) wire.Request {
	t.Helper()
	reqs := p.requests()
	if len(reqs) == 0 {
		t.Fatal("no requests")
	}
	return reqs[len(reqs)-1]
}

// TestSteeringSupersedesFinalReply steers a retained run while request 1 is
// outstanding: reply 1 does not complete it, request 2 carries reply 1 and
// the steering, and reply 2 completes it. A later continuation sends the
// steering exactly where it was sent.
func TestSteeringSupersedesFinalReply(t *testing.T) {
	dir, home := workspace(t)
	g := newGate()
	p := gatedScripted(t, g, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			g.hold()
			return answer("draft", usagePresent)
		case 1:
			return answer("final", usagePresent)
		}
		return answer("ok", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, "--retain-context", primaryTask)
	line := primary.await(t, "conversation=")
	conv, run := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived)

	id, diag := steerOK(t, dir, home, "steer", run[:8], "use plan B")
	wantParts(t, diag, "run="+run, "conversation="+conv, "state=pending in_flight=request", "next safe boundary")

	g.open()
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != "draftfinal" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
	lines := workLines(t, dir, home, run)
	req2 := secondRequest(t, lines)
	wantParts(t, pdiag, "steering phase=superseded", "steering phase=delivered id="+id+" request="+req2, "requests=2")
	if lines[len(lines)-1] != "outcome completed" {
		t.Errorf("outcome %q", lines[len(lines)-1])
	}
	if got := lineFor(t, lines, "steering ", ""); got != fmt.Sprintf("steering %s seq=1 state=delivered request=%s", id, req2) {
		t.Errorf("steering line %q", got)
	}
	reqs := p.requests()
	second := []string{"user: " + primaryTask, "assistant: draft", "user: " + steeringText(id, "use plan B")}
	wantMessages(t, reqs[1].Messages, second)

	transcript, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume", conv)
	wantParts(t, transcript, "user: "+primaryTask+"\nsteer [delivered]: use plan B\nassistant [completed]: draftfinal")

	if _, diag, code = runChild(t, dir, env, "resume", conv, "next"); code != 0 {
		t.Fatalf("continuation: status %d:\n%s", code, diag)
	}
	wantMessages(t, lastRequest(t, p).Messages, append(second, "assistant: final", "user: next"))
}

// TestSteeringStopsStaleToolCall steers an agent run while request 1 is
// outstanding: reply 1's calls never start, have no operation and are
// answered with a fixed result in request 2, which delivers the steering.
func TestSteeringStopsStaleToolCall(t *testing.T) {
	dir, home := workspace(t)
	count := filepath.Join(t.TempDir(), "count")
	g := newGate()
	p := gatedScripted(t, g, func(n int, _ wire.Request) string {
		if n == 0 {
			g.hold()
			return calls("", callBlock("w1", "write", `{"path":"out.txt","content":"old plan"}`), callBlock("l1", "list", `{"path":"."}`))
		}
		return answer("revised", "")
	})
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_COUNT="+count))
	primary := spawn(t, dir, env, primaryTask)
	run := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)
	id, _ := steerOK(t, dir, home, "steer", run, "do not write anything")
	g.open()
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != "revised" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
	wantParts(t, pdiag, "steering pending: call position=0 tool=write not started", "steering pending: call position=1 tool=list not started")
	if _, err := os.Stat("out.txt"); !os.IsNotExist(err) {
		t.Errorf("out.txt exists: %v", err)
	}
	if n := countLines(t, count); n != 0 {
		t.Errorf("handlers ran %d times", n)
	}
	lines := workLines(t, dir, home, run)
	for _, l := range lines {
		if strings.HasPrefix(l, "operation ") {
			t.Errorf("operation recorded: %s", l)
		}
	}
	lineFor(t, lines, "call ", `call="w1" tool=write state=not_started`)
	lineFor(t, lines, "call ", `call="l1" tool=list state=not_started`)
	lineFor(t, lines, "steering "+id, "state=delivered request="+secondRequest(t, lines))
	wantMessages(t, p.requests()[1].Messages, []string{
		"user: " + primaryTask,
		`assistant: call(w1 write {"path":"out.txt","content":"old plan"}) | call(l1 list {"path":"."})`,
		"tool[w1 write error=true]: " + steeredResult,
		"tool[l1 list error=true]: " + steeredResult,
		"user: " + steeringText(id, "do not write anything"),
	})
}

// TestSteeringDuringTool steers while a tool runs: steer reports the
// operation, the tool finishes, and request 2 delivers the steering after
// its result.
func TestSteeringDuringTool(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "notes.txt", "hello\n")
	fifo := mkfifo(t)
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", callBlock("r1", "read", `{"path":"notes.txt"}`))
		}
		return answer("done", "")
	})
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home, "CALLOSUM_TEST_GATE=before-effect="+fifo))
	primary := spawn(t, dir, env, primaryTask)
	run := field(t, primary.await(t, "conversation="), "run=")
	held := openGate(t, primary, fifo) // the read handler is about to run

	lines := workLines(t, dir, home, run)
	op := field(t, lineFor(t, lines, "operation ", "tool=read"), "operation ")
	id, diag := steerOK(t, dir, home, "steer", run, "summarize instead")
	wantParts(t, diag, "in_flight=operation:"+op+" tool=read")
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != "done" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
	lines = workLines(t, dir, home, run)
	wantParts(t, lineFor(t, lines, "operation "+op, ""), "outcome=ok")
	lineFor(t, lines, "steering "+id, "state=delivered request="+secondRequest(t, lines))
	msgs := p.requests()[1].Messages
	if len(msgs) != 4 || msgs[2].Role != soma.RoleTool || msgs[2].IsError || !strings.Contains(msgs[2].Text(), "hello") ||
		describe(msgs[3]) != "user: "+steeringText(id, "summarize instead") {
		t.Errorf("request 2:\n%s", strings.Join(describeAll(msgs), "\n"))
	}
}

// TestSteeringOrderAndDedupe delivers two steers in acceptance order in one
// request; a resend reports the original without a new record and reusing
// a request ID for anything else is refused.
func TestSteeringOrderAndDedupe(t *testing.T) {
	dir, home := workspace(t)
	g := newGate()
	p := gatedScripted(t, g, func(n int, _ wire.Request) string {
		if n == 0 {
			g.hold()
			return answer("draft", "")
		}
		return answer("final", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, "--request-id", "primary-1", primaryTask)
	run := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)

	first, _ := steerOK(t, dir, home, "--request-id", "s-1", "steer", run, "first")
	second, _ := steerOK(t, dir, home, "--request-id", "s-2", "steer", run, "second")
	resent, diag := steerOK(t, dir, home, "--request-id", "s-1", "steer", run, "first")
	if resent != first || !strings.Contains(diag, "state=pending request=none") || !strings.Contains(diag, "nothing new was recorded") {
		t.Errorf("resend reported %s:\n%s", resent, diag)
	}
	for _, args := range [][]string{
		{"--request-id", "s-1", "steer", run, "other"},
		{"--request-id", "primary-1", "steer", run, "third"},
	} {
		refusal, code := steerCmd(t, dir, home, args...)
		if code != 1 || !strings.Contains(refusal, "already used for other input") || !strings.Contains(refusal, "nothing was recorded") {
			t.Errorf("%v: status %d:\n%s", args, code, refusal)
		}
	}
	if n := steeringCount(t, home); n != 2 {
		t.Fatalf("steering rows = %d, want 2", n)
	}

	g.open()
	if out, pdiag, code := primary.wait(t); code != 0 || out != "draftfinal" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
	wantMessages(t, p.requests()[1].Messages, []string{
		"user: " + primaryTask, "assistant: draft",
		"user: " + steeringText(first, "first") + " | " + steeringText(second, "second"),
	})
	lines := workLines(t, dir, home, run)
	req2 := secondRequest(t, lines)
	lineFor(t, lines, "steering "+first, "seq=1 state=delivered request="+req2)
	lineFor(t, lines, "steering "+second, "seq=2 state=delivered request="+req2)
	_, diag = steerOK(t, dir, home, "--request-id", "s-2", "steer", run, "second")
	wantParts(t, diag, "steering="+second, "state=delivered request="+req2)
}

// TestSteeringNeverChangesTools steers a run not to write: steering is
// advice for the model, not a restriction, so every request still offers
// the full durable toolset and a later write takes effect.
func TestSteeringNeverChangesTools(t *testing.T) {
	dir, home := workspace(t)
	g := newGate()
	p := gatedScripted(t, g, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			g.hold()
			return answer("draft", "")
		case 1:
			return calls("", callBlock("w1", "write", `{"path":"out.txt","content":"x"}`))
		}
		return answer("wrote anyway", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, primaryTask)
	run := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)
	steerOK(t, dir, home, "steer", run, "only read from now on")
	g.open()
	if _, pdiag, code := primary.wait(t); code != 0 {
		t.Fatalf("primary: status %d:\n%s", code, pdiag)
	}
	if got, err := os.ReadFile("out.txt"); err != nil || string(got) != "x" {
		t.Errorf("out.txt = %q, %v", got, err)
	}
	reqs := p.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	for _, req := range reqs {
		wantTools(t, req, durableTools...)
	}
	lines := workLines(t, dir, home, run)
	wantParts(t, lines[0], "tools=agent")
	wantParts(t, lineFor(t, lines, "operation ", ""), "tool=write decision=allowed outcome=ok effect=confirmed")
}

// TestSteeringRefusals refuses unknown, other-workspace, killed, finishing
// and finished runs, and misuse, recording nothing and contacting no model.
func TestSteeringRefusals(t *testing.T) {
	dir, home := workspace(t)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	quick := newScripted(t, func(int, wire.Request) string { return answer("quick", "") })
	quickEnv := runtimeFixtureEnv(append(quick.env(), "CALLOSUM_HOME="+home))
	// The killed run ends before the live run starts: one agent run at a
	// time works in a directory.
	_, diag, code := runChild(t, dir, append(quickEnv, "CALLOSUM_TEST_BARRIER=after-input"), "killed task")
	if code != killed {
		t.Fatalf("killed run: status %d:\n%s", code, diag)
	}
	killedRun := field(t, diag, "run=")

	g := newGate()
	live := gatedScripted(t, g, func(int, wire.Request) string {
		g.hold()
		return answer("done", "")
	})
	liveEnv := append(live.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, liveEnv)
	primary := spawn(t, dir, liveEnv, primaryTask)
	liveRun := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)

	// The finishing run works in the other directory, where the live run
	// is from a different workspace.
	fifo := mkfifo(t)
	finishing := spawn(t, other, append(quickEnv, "CALLOSUM_TEST_GATE=after-close="+fifo), "finishing task")
	finishingRun := field(t, finishing.await(t, "conversation="), "run=")
	held := openGate(t, finishing, fifo) // acceptance is closed, the outcome not yet recorded

	for _, tc := range []struct {
		name string
		dir  string
		args []string
		code int
		want string
	}{
		{"unknown run", dir, []string{"steer", "abcdef12", "x"}, 1, "no run with that ID"},
		{"other workspace", other, []string{"steer", liveRun, "x"}, 1, "different workspace"},
		{"killed run", dir, []string{"steer", killedRun, "x"}, 1, "not active"},
		{"finishing run", other, []string{"steer", finishingRun, "x"}, 1, "the run is finishing"},
		{"too long", dir, []string{"steer", liveRun, strings.Repeat("x", 16385)}, 1, "at most 16384 bytes"},
		{"limit flag", dir, []string{"--max-requests", "3", "steer", liveRun, "x"}, 2, "Usage:"},
		{"timeout", dir, []string{"--timeout", "1m", "steer", liveRun, "x"}, 2, "Usage:"},
		{"retain flag", dir, []string{"--retain-context", "steer", liveRun, "x"}, 2, "Usage:"},
		{"ephemeral", dir, []string{"--ephemeral", "steer", liveRun, "x"}, 2, "Usage:"},
		{"missing message", dir, []string{"steer", liveRun}, 2, "Usage:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, status := steerCmd(t, tc.dir, home, tc.args...)
			if status != tc.code || !strings.Contains(got, tc.want) {
				t.Errorf("status %d, want %d with %q:\n%s", status, tc.code, tc.want, got)
			}
			if status == 1 && !strings.HasSuffix(strings.TrimSpace(got), "nothing was recorded") {
				t.Errorf("refusal does not end with nothing was recorded:\n%s", got)
			}
		})
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if _, fdiag, status := finishing.wait(t); status != 0 {
		t.Fatalf("finishing run: status %d:\n%s", status, fdiag)
	}
	diag, code = steerCmd(t, other, home, "steer", finishingRun, "x")
	if code != 1 || !strings.Contains(diag, "not active") {
		t.Errorf("finished run: status %d:\n%s", code, diag)
	}
	if n := steeringCount(t, home); n != 0 {
		t.Errorf("refusals recorded %d steering rows", n)
	}
	g.open()
	if _, pdiag, code := primary.wait(t); code != 0 {
		t.Fatalf("primary: status %d:\n%s", code, pdiag)
	}
	if n := len(live.requests()); n != 1 {
		t.Errorf("live run sent %d requests, want 1", n)
	}
}

// TestSteeringCancelledStaysUndelivered cancels a run with pending
// steering: it stays undelivered, resume shows it, and a continuation does
// not send it.
func TestSteeringCancelledStaysUndelivered(t *testing.T) {
	dir, home := workspace(t)
	g := newGate()
	p := gatedScripted(t, g, func(n int, _ wire.Request) string {
		if n == 0 {
			g.hold()
		}
		return answer("ok", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, primaryTask)
	line := primary.await(t, "conversation=")
	conv, run := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived)
	id, _ := steerOK(t, dir, home, "steer", run, "ABANDONED-STEER")
	if err := primary.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if _, pdiag, code := primary.wait(t); code != 130 {
		t.Fatalf("primary: status %d:\n%s", code, pdiag)
	}
	lineFor(t, workLines(t, dir, home, run), "steering "+id, "state=undelivered request=none")
	transcript, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume", conv)
	wantParts(t, transcript, "steer [undelivered]: ABANDONED-STEER")
	if _, diag, code := runChild(t, dir, env, "resume", conv, "next"); code != 0 {
		t.Fatalf("continuation: status %d:\n%s", code, diag)
	}
	if n := len(requestsWith(p.requests(), "ABANDONED-STEER")); n != 0 {
		t.Errorf("undelivered steering sent in %d requests", n)
	}
}

// TestSummarizedContinuationCarriesSteering steers a run that retains
// nothing and makes no tool call: a continuation of the summarized run
// appends the delivered steering to its prompt.
func TestSummarizedContinuationCarriesSteering(t *testing.T) {
	dir, home := workspace(t)
	g := newGate()
	p := gatedScripted(t, g, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			g.hold()
			return answer("draft", "")
		case 1:
			return answer("final", "")
		}
		return answer("ok", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, primaryTask)
	line := primary.await(t, "conversation=")
	conv, run := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived)
	id, diag := steerOK(t, dir, home, "steer", run, "be brief")
	wantParts(t, diag, "in_flight=request")
	g.open()
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != "draftfinal" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
	lines := workLines(t, dir, home, run)
	req2 := secondRequest(t, lines)
	wantParts(t, pdiag, "steering phase=superseded", "steering phase=delivered id="+id+" request="+req2, "requests=2")
	reqs := p.requests()
	steer := steeringText(id, "be brief")
	wantMessages(t, reqs[1].Messages, []string{"user: " + primaryTask, "assistant: draft", "user: " + steer})
	if _, diag, code = runChild(t, dir, env, "resume", conv, "next"); code != 0 {
		t.Fatalf("continuation: status %d:\n%s", code, diag)
	}
	wantMessages(t, lastRequest(t, p).Messages, []string{"user: " + primaryTask + " | " + steer, "assistant: draftfinal", "user: next"})
}

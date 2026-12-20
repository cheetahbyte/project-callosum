package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// Run budget tests (spec 0026): the root's request and call limits, the
// children's defaults, the shared tree limit and long foreground checks.

func shellBlock(id, command string, timeout int) string {
	return callBlock(id, "shell", fmt.Sprintf(`{"command":%q,"timeout_seconds":%d}`, command, timeout))
}

// exitCodes returns the exit codes stderr shows, in order.
func exitCodes(diag string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`exit_code=(-?\d+)`).FindAllStringSubmatch(diag, -1) {
		out = append(out, m[1])
	}
	return out
}

// wantSettled checks that the history of run records a terminal outcome
// and leaves no operation unsettled or with an unknown effect.
func wantSettled(t *testing.T, dir, home, run, outcome string) []string {
	t.Helper()
	lines := workLines(t, dir, home, run)
	wantParts(t, lines[0], "state="+outcome+" ")
	if last := lines[len(lines)-1]; last != "outcome "+outcome {
		t.Errorf("last history line %q", last)
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "operation ") && (strings.Contains(l, "outcome=unsettled") || strings.Contains(l, "effect=unknown")) ||
			strings.HasPrefix(l, "call ") && strings.Contains(l, "state=unknown") {
			t.Errorf("unsettled record %q", l)
		}
	}
	return lines
}

const repairCheck = "grep -qx fixed b.txt && grep -qx fixed c.txt"

// TestLongRepairTurn: with default limits a durable native run takes ten
// model requests and seventeen tool calls (more than the library defaults
// of 8 and 16) to inspect, fail a check, repair twice and prove the fix.
func TestLongRepairTurn(t *testing.T) {
	dir, home := workspace(t)
	for _, f := range []string{"a.txt", "notes.txt", "d.txt", "e.txt"} {
		writeFile(t, f, "context\n")
	}
	writeFile(t, "b.txt", "broken\n")
	writeFile(t, "c.txt", "broken\n")
	edit := func(req wire.Request, readCall, path string) string {
		rev := revisionOf(t, toolResult(t, req, readCall))
		return callBlock("e-"+path, "edit", fmt.Sprintf(`{"path":%q,"revision":%q,"old":"broken","new":"fixed"}`, path, rev))
	}
	read := func(id, path string) string { return callBlock(id, "read", fmt.Sprintf(`{"path":%q}`, path)) }
	list := func(id string) string { return callBlock(id, "list", `{"path":"."}`) }
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", list("l1"), read("ra", "a.txt"), read("rn", "notes.txt"), read("rd", "d.txt"))
		case 1:
			return calls("", read("rb", "b.txt"), read("rc", "c.txt"), read("re", "e.txt"), list("l2"))
		case 2:
			return calls("", shellBlock("s1", repairCheck, 60))
		case 3:
			return calls("", edit(req, "rb", "b.txt"))
		case 4:
			return calls("", shellBlock("s2", repairCheck, 60))
		case 5:
			return calls("", read("rc2", "c.txt"))
		case 6:
			return calls("", edit(req, "rc2", "c.txt"))
		case 7:
			return calls("", shellBlock("s3", repairCheck, 60))
		case 8:
			return calls("", read("vb", "b.txt"), read("vc", "c.txt"), list("l3"))
		case 9:
			return answer("repaired", "")
		}
		t.Errorf("request %d after the final answer", n)
		return answer("no", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	code := run([]string{"--allow-native", "fix the failing check"}, &out, &diag)
	d := diag.String()
	if code != 0 || out.String() != "repaired" {
		t.Fatalf("status %d stdout %q:\n%s", code, out.String(), d)
	}
	b, errB := os.ReadFile("b.txt")
	c, errC := os.ReadFile("c.txt")
	if string(b) != "fixed\n" || string(c) != "fixed\n" || errB != nil || errC != nil {
		t.Errorf("b.txt = %q (%v), c.txt = %q (%v)", b, errB, c, errC)
	}
	if got := strings.Join(exitCodes(d), ","); got != "1,1,0" {
		t.Errorf("exit codes %s, want 1,1,0:\n%s", got, d)
	}
	wantParts(t, d, "outcome=completed", "requests=10 calls=17")
	if n := len(p.requests()); n != 10 {
		t.Errorf("%d requests, want 10", n)
	}
	wantSettled(t, dir, home, field(t, d, "run="), "completed")
}

// TestRunLimitsStopBeforeDispatch: a run that reaches --max-requests or
// --max-calls fails with the limit it reached. The calls of the reply it
// could not follow up never run, and the history settles every operation.
func TestRunLimitsStopBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		first string // the first reply's calls
		want  string
	}{
		{"requests", []string{"--max-requests", "2"}, callBlock("rb", "read", `{"path":"b.txt"}`),
			"the model did not finish within 2 requests"},
		{"calls", []string{"--max-calls", "2"}, callBlock("rb", "read", `{"path":"b.txt"}`) + "," + callBlock("rc", "read", `{"path":"c.txt"}`),
			"the model asked for more than 2 tool calls in total"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, home := workspace(t)
			writeFile(t, "b.txt", "broken\n")
			writeFile(t, "c.txt", "broken\n")
			p := newScripted(t, func(n int, req wire.Request) string {
				switch n {
				case 0:
					return calls("", tc.first)
				case 1:
					rev := revisionOf(t, toolResult(t, req, "rb"))
					return calls("",
						callBlock("eb", "edit", fmt.Sprintf(`{"path":"b.txt","revision":%q,"old":"broken","new":"fixed"}`, rev)),
						shellBlock("touch", "touch marker", 60))
				}
				t.Errorf("request %d after the limit", n)
				return answer("no", "")
			})
			p.setenv(t)
			var out, diag bytes.Buffer
			code := run(append(tc.flags, "--allow-native", "fix it"), &out, &diag)
			d := diag.String()
			if code != 1 {
				t.Fatalf("status %d:\n%s", code, d)
			}
			wantParts(t, d, "outcome=failed", tc.want)
			if got, _ := os.ReadFile("b.txt"); string(got) != "broken\n" {
				t.Errorf("b.txt = %q: a call beyond the limit ran", got)
			}
			if _, err := os.Stat("marker"); !os.IsNotExist(err) {
				t.Errorf("marker exists: a call beyond the limit ran (%v)", err)
			}
			if strings.Contains(d, "tool=edit") || strings.Contains(d, "tool=shell") {
				t.Errorf("a call beyond the limit started:\n%s", d)
			}
			if n := len(p.requests()); n != 2 {
				t.Errorf("%d requests, want 2", n)
			}
			lines := wantSettled(t, dir, home, field(t, d, "run="), "failed")
			for _, id := range []string{"eb", "touch"} {
				call := fmt.Sprintf("call=%q", id)
				wantParts(t, lineFor(t, lines, "call ", call), "state=not_started")
				for _, l := range lines {
					if strings.HasPrefix(l, "operation ") && strings.Contains(l, call) {
						t.Errorf("refused call has an operation: %s", l)
					}
				}
			}
		})
	}
}

// TestLimitFlagValidation: out-of-range limits, and limits for commands
// that start no root run of their own, are usage errors that contact
// nothing and touch no data. The bounds themselves are accepted.
func TestLimitFlagValidation(t *testing.T) {
	t.Chdir(t.TempDir())
	home := filepath.Join(t.TempDir(), "data")
	t.Setenv("CALLOSUM_HOME", home)
	p := newScripted(t, func(int, wire.Request) string { return answer("ok", "") })
	p.setenv(t)
	for _, args := range [][]string{
		{"--max-requests", "0", "prompt"},
		{"--max-requests", "65", "prompt"},
		{"--max-requests", "many", "prompt"},
		{"--max-requests", "-1", "prompt"},
		{"--max-calls", "0", "prompt"},
		{"--max-calls", "257", "prompt"},
		{"--ephemeral", "--max-requests", "65", "prompt"},
		{"--max-requests", "10", "ask", "abcd", "question"},
		{"--max-calls", "10", "steer", "abcd", "message"},
		{"--max-requests", "10", "history", "abcd"},
		{"--max-calls", "10", "history", "--path", "a.txt"},
		{"--max-requests", "10", "resume"},
		{"--max-calls", "10", "resume", "abcd"},
		{"--max-requests", "10", "resume", "--context", "abcd"},
	} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 || !strings.Contains(diag.String(), "Usage:") {
			t.Errorf("%q: status %d stderr %q", args, code, diag.String())
		}
	}
	if n := len(p.requests()); n != 0 {
		t.Errorf("usage errors sent %d requests", n)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("usage errors touched the data directory: %v", err)
	}
	var out, diag bytes.Buffer
	if code := run([]string{"--ephemeral", "--max-requests", "64", "--max-calls", "256", "prompt"}, &out, &diag); code != 0 || out.String() != "ok" {
		t.Fatalf("bounds refused: status %d stderr %q", code, diag.String())
	}
}

// TestHandoffRunHonorsLimitFlags: a handoff starts a new run, so its
// limit flags bound that run like any other; the source conversation is
// unchanged and can still be continued.
func TestHandoffRunHonorsLimitFlags(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "a.txt", "alpha\n")
	p := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return answer("first", "")
		case 1:
			return calls("", callBlock("g1", "grep", `{"pattern":"alpha"}`))
		case 2:
			return answer("continued", "")
		}
		t.Errorf("request %d after the limit", n)
		return answer("no", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"first prompt"}, &out, &diag); code != 0 {
		t.Fatalf("first: status %d:\n%s", code, diag.String())
	}
	conv := field(t, diag.String(), "conversation=")
	out.Reset()
	diag.Reset()
	code := run([]string{"--read-only", "--max-requests", "1", "handoff", conv, "search it"}, &out, &diag)
	d := diag.String()
	if code != 1 {
		t.Fatalf("handoff: status %d:\n%s", code, d)
	}
	wantParts(t, d, "outcome=failed", "the model did not finish within 1 requests")
	if field(t, d, "conversation=") == conv {
		t.Errorf("the handoff continued conversation %s", conv)
	}
	wantSettled(t, dir, home, field(t, d, "run="), "failed")
	out.Reset()
	diag.Reset()
	if code := run([]string{"resume", conv, "again"}, &out, &diag); code != 0 || out.String() != "continued" {
		t.Fatalf("resume source: status %d stdout %q:\n%s", code, out.String(), diag.String())
	}
	if n := len(p.requests()); n != 3 {
		t.Errorf("%d requests, want 3", n)
	}
}

// TestChildrenKeepDefaultBudget: a delegated child that never finishes is
// stopped at the library's 8 requests, even under a root with
// --max-requests 20; the root receives its failure and completes.
func TestChildrenKeepDefaultBudget(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case from(req, "CHILD-LOOP"):
			return calls("", callBlock(fmt.Sprintf("l%d", replies(req)), "list", `{"path":"."}`))
		case hasNotice(req, ""):
			return answer("root done", "")
		case replies(req) == 0:
			return calls("", delegateBlock("d1", map[string]any{"brief": "CHILD-LOOP", "tools": "read_only"}))
		}
		return answer("waiting", "")
	})
	out, diag, code := runChild(t, dir, append(p.env(), "CALLOSUM_HOME="+home), "--read-only", "--max-requests", "20", rootTask)
	// Its yielding reply ("waiting") streams first when the child is still
	// running at the root's second request.
	if code != 0 || !strings.HasSuffix(out, "root done") {
		t.Fatalf("root: status %d stdout %q:\n%s", code, out, diag)
	}
	childRun := field(t, diag, "delegation child=")
	wantParts(t, diag, "delegation child="+childRun+" parent=", "state=settled outcome=failed requests=8")
	if n := len(requestsFrom(p, "CHILD-LOOP")); n != 8 {
		t.Errorf("%d child requests, want 8", n)
	}
	wantChildLimitNotice(t, p, childRun, "within 8 requests")
}

func wantChildLimitNotice(t *testing.T, p *scripted, child, limit string) {
	t.Helper()
	delivered := deliveries(p, child)
	if len(delivered) == 0 {
		t.Fatal("the child's result was not delivered")
	}
	for _, m := range delivered[0].Messages {
		if strings.Contains(m.Text(), noticeHead+child) {
			wantParts(t, m.Text(), "outcome=failed", limit)
			return
		}
	}
	t.Fatal("missing child notice")
}

func TestChildCallCeiling(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case from(req, "CHILD-CALLS"):
			n := replies(req)
			return calls("",
				callBlock(fmt.Sprintf("l%d-a", n), "list", `{"path":"."}`),
				callBlock(fmt.Sprintf("l%d-b", n), "list", `{"path":"."}`),
				callBlock(fmt.Sprintf("l%d-c", n), "list", `{"path":"."}`),
				callBlock(fmt.Sprintf("l%d-d", n), "list", `{"path":"."}`))
		case hasNotice(req, ""):
			return answer("root done", "")
		case replies(req) == 0:
			return calls("", delegateBlock("d1", map[string]any{"brief": "CHILD-CALLS", "tools": "read_only"}))
		}
		return answer("waiting", "")
	})
	out, diag, code := runChild(t, dir, append(p.env(), "CALLOSUM_HOME="+home), "--read-only", "--max-calls", "64", rootTask)
	if code != 0 || !strings.HasSuffix(out, "root done") {
		t.Fatalf("root: status %d stdout %q:\n%s", code, out, diag)
	}
	child := field(t, diag, "delegation child=")
	wantParts(t, lineFor(t, strings.Split(diag, "\n"), "delegation child="+child, "state=settled"), "outcome=failed requests=5")
	wantChildLimitNotice(t, p, child, "the model asked for more than 16 tool calls in total")
	lines := wantSettled(t, dir, home, child, "failed")
	wantParts(t, lineFor(t, lines, "call ", `call="l4-a"`), "state=not_started")
	if n := strings.Count(diag, "tool=list phase=started"); n != 16 {
		t.Errorf("started %d list calls, want 16", n)
	}
}

// TestTreeAllowsRootMaximum: the shared tree limit (64 by default) never
// stops a root that uses the largest --max-requests; its own limit does.
func TestTreeAllowsRootMaximum(t *testing.T) {
	if delegation.MaxRequests != runtime.MaxRequests {
		t.Fatalf("tree limit %d, root maximum %d", delegation.MaxRequests, runtime.MaxRequests)
	}
	dir, home := workspace(t)
	p := newScripted(t, func(_ int, req wire.Request) string {
		return calls("", callBlock(fmt.Sprintf("l%d", replies(req)), "list", `{"path":"."}`))
	})
	_, diag, code := runChild(t, dir, append(p.env(), "CALLOSUM_HOME="+home), "--read-only", "--max-requests", "64", rootTask)
	if code != 1 {
		t.Fatalf("root: status %d:\n%s", code, diag)
	}
	wantParts(t, diag, "outcome=failed", "the model did not finish within 64 requests")
	wantNone(t, "stderr", diag, "shared limit")
	if n := len(p.requests()); n != 64 {
		t.Errorf("%d requests, want 64", n)
	}
}

// TestLongTimeoutAccepted: a shell call may ask for a timeout far above the
// old maximum of 120 seconds; its command runs and its exit code shows.
func TestLongTimeoutAccepted(t *testing.T) {
	t.Chdir(t.TempDir())
	p := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls("", shellBlock("long", "exit 4", 600))
		}
		if last := lastMessage(req); last.CallID != "long" || last.IsError {
			t.Errorf("result %+v", last)
		}
		return answer("checked", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--ephemeral", "--allow-native", "run the check"}, &out, &diag); code != 0 || out.String() != "checked" {
		t.Fatalf("status %d stdout %q:\n%s", code, out.String(), diag.String())
	}
	wantParts(t, diag.String(), "tool=shell phase=finished outcome=ok", "shell_status=exited exit_code=4")
}

// TestLongCheckShowsProgress runs a real check that takes over two minutes
// and fails, repairs its input and reruns it. While the check runs, stderr
// shows its status every 30 s without anything polling. Set
// CALLOSUM_LONG_CHECK=1 to run it.
func TestLongCheckShowsProgress(t *testing.T) {
	if os.Getenv("CALLOSUM_LONG_CHECK") != "1" {
		t.Skip("set CALLOSUM_LONG_CHECK=1 to run a check that takes over two minutes")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, "input", "broken\n")
	writeFile(t, "check.sh", "echo started >> starts\nif grep -qx fixed input; then echo LONG-CHECK-PASSED; exit 0; fi\nsleep 125\necho LONG-CHECK-FAILED\nexit 3\n")
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", shellBlock("slow", "sh check.sh", 300))
		case 1:
			wantParts(t, lastMessage(req).Text(), "LONG-CHECK-FAILED")
			return calls("", callBlock("look", "read", `{"path":"input"}`))
		case 2:
			rev := revisionOf(t, lastMessage(req))
			return calls("", callBlock("fix", "edit", fmt.Sprintf(`{"path":"input","revision":%q,"old":"broken","new":"fixed"}`, rev)))
		case 3:
			return calls("", shellBlock("rerun", "sh check.sh", 300))
		case 4:
			wantParts(t, lastMessage(req).Text(), "LONG-CHECK-PASSED")
			return answer("passing", "")
		default:
			t.Errorf("unexpected request %d", n)
			return answer("no", "")
		}
	})
	c := spawn(t, dir, p.env(), "--ephemeral", "--allow-native", "make the check pass")
	c.await(t, "tool=shell phase=running")
	out, d, code := c.wait(t)
	if code != 0 || out != "passing" {
		t.Fatalf("status %d stdout %q:\n%s", code, out, d)
	}
	first := regexp.MustCompile(`operation=(\S+) tool=shell phase=started`).FindStringSubmatch(d) // the slow call's
	if first == nil {
		t.Fatalf("no shell call started:\n%s", d)
	}
	op := first[1]
	running := regexp.MustCompile(`(?m)^request=\S+ operation=`+regexp.QuoteMeta(op)+` tool=shell phase=running elapsed=\d+(m\d+)?s$`).FindAllString(d, -1)
	finished := strings.Index(d, "operation="+op+" tool=shell phase=finished")
	if len(running) < 3 || finished < 0 || strings.LastIndex(d, running[len(running)-1]) >= finished {
		t.Errorf("want at least 3 running lines before finish for %s, got %d:\n%s", op, len(running), d)
	}
	if got := strings.Join(exitCodes(d), ","); got != "3,0" {
		t.Errorf("exit codes %s, want 3,0", got)
	}
	wantParts(t, d, "outcome=completed", "requests=5 calls=4")
	if b, err := os.ReadFile("starts"); err != nil || string(b) != "started\nstarted\n" {
		t.Errorf("shell starts = %q, err = %v; want exactly two model-requested starts", b, err)
	}
}

// TestInterruptStopsRunningCheck: interrupting a durable run while its
// shell command runs stops the command at once, reports it cancelled and
// sends no further request.
func TestInterruptStopsRunningCheck(t *testing.T) {
	dir, home := workspace(t)
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", shellBlock("slow", "echo started >> starts; sleep 600", 900))
		}
		t.Errorf("request %d after the interrupt", n)
		return answer("no", "")
	})
	start := time.Now()
	c := spawn(t, dir, append(p.env(), "CALLOSUM_HOME="+home), "--timeout", "45s", "--allow-native", "run the long check")
	starts := filepath.Join(dir, "starts")
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	for {
		if b, _ := os.ReadFile(starts); string(b) == "started\n" { //nolint:gosec // The test’s own marker.
			break
		}
		select {
		case <-ticks.C:
		case <-c.done:
			t.Fatalf("command did not start:\n%s", c.stderr())
		}
	}
	if err := c.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	_, diag, code := c.wait(t)
	if code != 130 {
		t.Fatalf("status %d:\n%s", code, diag)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Errorf("the run took %s: the command was not stopped", elapsed)
	}
	wantParts(t, diag, "tool=shell phase=finished outcome=cancelled", "shell_status=cancelled", "outcome=cancelled")
	if b, err := os.ReadFile(starts); err != nil || string(b) != "started\n" { //nolint:gosec // The test’s own marker.
		t.Fatalf("shell starts = %q, err = %v; want exactly one start", b, err)
	}
	if n := len(p.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	lines := workLines(t, dir, home, field(t, diag, "run="))
	wantParts(t, lineFor(t, lines, "operation ", "tool=shell"), "outcome=cancelled", "effect=unknown")
}

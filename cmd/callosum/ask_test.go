package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const (
	primaryTask  = "PRIMARY-TASK"
	sideQuestion = "SIDE-QUESTION"
)

// child is a command process running in the background.
type child struct {
	cmd *exec.Cmd
	out bytes.Buffer
	// lines receives each stderr line as it is written.
	lines chan string
	mu    sync.Mutex
	diag  []string
	done  chan struct{}
}

// spawn starts the command in a new process like runChild without waiting
// for it. Unlike startChild, it keeps stdout and the exit status.
func spawn(t *testing.T, dir string, env []string, args ...string) *child {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^$", "--"}, args...)...) //nolint:gosec // Re-executes this test binary with fixture arguments only.
	cmd.Dir = dir
	cmd.Env = append([]string{"CALLOSUM_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0"}, env...)
	c := &child{cmd: cmd, lines: make(chan string, 64), done: make(chan struct{})}
	cmd.Stdout = &c.out
	pipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(c.done)
		defer close(c.lines)
		scan := bufio.NewScanner(pipe)
		for scan.Scan() {
			c.mu.Lock()
			c.diag = append(c.diag, scan.Text())
			c.mu.Unlock()
			select {
			case c.lines <- scan.Text():
			default:
			}
		}
		_, _ = io.Copy(io.Discard, pipe)
	}()
	return c
}

// await returns the first stderr line containing part.
func (c *child) await(t *testing.T, part string) string {
	t.Helper()
	for line := range c.lines {
		if strings.Contains(line, part) {
			return line
		}
	}
	t.Fatalf("stderr ended without %q:\n%s", part, c.stderr())
	return ""
}

// until waits for gate, failing if the process exits first.
func (c *child) until(t *testing.T, gate <-chan struct{}) {
	t.Helper()
	select {
	case <-gate:
	case <-c.done:
		t.Fatalf("process exited before the gate opened:\n%s", c.stderr())
	}
}

func (c *child) stderr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.diag, "\n")
}

// wait waits for the process and returns its stdout, stderr and status.
func (c *child) wait(t *testing.T) (stdout, stderr string, code int) {
	t.Helper()
	<-c.done
	err := c.cmd.Wait()
	if exit, ok := err.(*exec.ExitError); ok { //nolint:errorlint // Wait returns *exec.ExitError unwrapped.
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return c.out.String(), c.stderr(), code
}

// gatedPrimary answers the primary task only once release is closed, after
// signalling arrived, and answers anything else at once.
type gatedPrimary struct {
	arrived, release chan struct{}
	side             chan struct{} // closed when a side question arrives, if blockSide
	blockSide        bool
	once, sideOnce   sync.Once
}

// gatedProvider starts a loopback provider answering with a new gate. The
// gate opens before the provider closes, so no handler stays blocked.
func gatedProvider(t *testing.T, blockSide bool) (*gatedPrimary, *scripted) {
	t.Helper()
	g := &gatedPrimary{arrived: make(chan struct{}), release: make(chan struct{}), side: make(chan struct{}), blockSide: blockSide}
	p := newScripted(t, g.step)
	t.Cleanup(g.open)
	return g, p
}

func (g *gatedPrimary) open() {
	select {
	case <-g.release:
	default:
		close(g.release)
	}
}

func (g *gatedPrimary) step(_ int, req wire.Request) string {
	switch text := lastMessage(req).Text(); text {
	case primaryTask:
		g.once.Do(func() { close(g.arrived) })
		<-g.release
		return answer("primary done", usagePresent)
	case sideQuestion:
		g.sideOnce.Do(func() { close(g.side) })
		if g.blockSide {
			<-g.release
		}
		return answer("side answer", usagePresent)
	}
	return answer("other", "")
}

// requestsWith returns the requests whose messages contain text.
func requestsWith(reqs []wire.Request, text string) []wire.Request {
	var out []wire.Request
	for _, r := range reqs {
		if slices.ContainsFunc(r.Messages, func(m soma.Message) bool { return strings.Contains(m.Text(), text) }) {
			out = append(out, r)
		}
	}
	return out
}

// TestSideQuestionDuringActiveRun asks a question from a second process
// while the primary run is blocked inside its model request: the answer
// completes first, in a separate run with only the question as context and
// no tools, and the primary then completes unaware of it.
func TestSideQuestionDuringActiveRun(t *testing.T) {
	dir, _ := workspace(t)
	home := shortHome(t)
	writeFile(t, "notes.txt", "hello\n")
	g, p := gatedProvider(t, false)
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)

	primary := spawn(t, dir, env, "--request-id", "primary-1", primaryTask)
	line := primary.await(t, "conversation=")
	primaryConv, primaryRun := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived) // the primary is live and inside its model request

	out, diag, code := runChild(t, dir, env, "--request-id", "side-1", "ask", primaryRun[:8], sideQuestion)
	if code != 0 || out != "side answer" {
		t.Fatalf("ask: status %d stdout %q stderr:\n%s", code, out, diag)
	}
	sideConv, sideRun := field(t, diag, "conversation="), field(t, diag, "run=")
	if !strings.Contains(diag, "side_of="+primaryRun) || sideConv == primaryConv || sideRun == primaryRun {
		t.Fatalf("side run not separate or not linked:\n%s", diag)
	}
	select {
	case <-primary.done:
		t.Fatalf("primary ended before release:\n%s", primary.stderr())
	default:
	}
	// The primary is still live while the side run is already complete.
	wantParts(t, workLines(t, dir, home, primaryRun)[0], "live=true")
	side := workLines(t, dir, home, sideRun)
	wantParts(t, side[0], "side_of="+primaryRun, "conversation="+sideConv, "live=false")
	if side[len(side)-1] != "outcome completed" {
		t.Errorf("side outcome %q", side[len(side)-1])
	}
	wantParts(t, side[0], "tools=none")

	g.open()
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != "primary done" {
		t.Fatalf("primary: status %d stdout %q stderr:\n%s", code, out, pdiag)
	}

	reqs := p.requests()
	if len(reqs) != 2 {
		t.Fatalf("sent %d requests, want 2", len(reqs))
	}
	asked := requestsWith(reqs, sideQuestion)
	if len(asked) != 1 {
		t.Fatalf("question reached %d requests, want only its own", len(asked))
	}
	wantMessages(t, asked[0].Messages, []string{"user: " + sideQuestion})
	if len(asked[0].Tools) != 0 {
		t.Errorf("side request offered %d tools though the primary is an agent run", len(asked[0].Tools))
	}
	if prim := requestsWith(reqs, primaryTask); len(prim) != 1 {
		t.Errorf("primary requests = %d, want 1", len(prim))
	} else {
		wantTools(t, prim[0], durableTools...)
	}

	primaryLines := workLines(t, dir, home, primaryRun)
	wantParts(t, primaryLines[0], "side_of=none", "live=false")
	wantParts(t, primaryLines[0], "tools=agent")
	for _, l := range slices.Concat(side, primaryLines) {
		if strings.Contains(l, "grant") {
			t.Errorf("a new run records a grant: %q", l)
		}
	}
	if primaryLines[len(primaryLines)-1] != "outcome completed" {
		t.Errorf("primary outcome %q", primaryLines[len(primaryLines)-1])
	}
	if a, b := field(t, primaryLines[0], "agent="), field(t, side[0], "agent="); a != b {
		t.Errorf("side agent %s, want the primary's %s", b, a)
	}
	transcript, _, code := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume", primaryConv)
	if code != 0 || strings.Contains(transcript, sideQuestion) || strings.Contains(transcript, "side answer") {
		t.Errorf("primary transcript (status %d) holds the side exchange:\n%s", code, transcript)
	}

	// Resending the same ask after the primary finished reports the
	// original side run and sends nothing.
	_, diag, code = runChild(t, dir, env, "--request-id", "side-1", "ask", primaryRun, sideQuestion)
	if code != 0 || !strings.Contains(diag, "already accepted as run "+sideRun) {
		t.Errorf("resend: status %d stderr:\n%s", code, diag)
	}
	if n := len(p.requests()); n != 2 {
		t.Errorf("resend sent %d requests", n-2)
	}
}

// TestSideQuestionRefusals refuses to ask anything but a live run in this
// workspace with the same provider binding, and sends nothing.
func TestSideQuestionRefusals(t *testing.T) {
	dir, _ := workspace(t)
	home := shortHome(t)
	g, p := gatedProvider(t, false)
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}

	startSessionHost(t, other, env)
	primary := spawn(t, dir, env, "--request-id", "primary-2", primaryTask)
	primaryRun := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)

	// A hosted client does not override its host's environment. Test the
	// bound-provider refusal at the runtime seam with different defaults.
	otherUpstream := runtimeFixtureEnv(slices.Concat(env, []string{"SOMA_UPSTREAM=other-upstream"}))
	for _, tc := range []struct {
		name, dir string
		env       []string
		args      []string
		code      int
		want      string
	}{
		{"unknown run", dir, env, []string{"ask", "abcdef12", sideQuestion}, 1, "no run with that ID"},
		{"other workspace", other, env, []string{"ask", primaryRun, sideQuestion}, 1, "different workspace"},
		{"other model", dir, env, []string{"--model", "other-model", "ask", primaryRun, sideQuestion}, 1, `bound to model "test-model"`},
		{"other upstream", dir, otherUpstream, []string{"ask", primaryRun, sideQuestion}, 1, "different endpoint, upstream or model"},
		{"request ID of a prompt", dir, env, []string{"--request-id", "primary-2", "ask", primaryRun, primaryTask}, 1, "already used for other input"},
		{"limit flag", dir, env, []string{"--max-calls", "3", "ask", primaryRun, sideQuestion}, 2, "Usage:"},
		{"retain flag", dir, env, []string{"--retain-context", "ask", primaryRun, sideQuestion}, 2, "Usage:"},
		{"context flag", dir, env, []string{"--max-context-bytes", "100", "ask", primaryRun, sideQuestion}, 2, "Usage:"},
		{"ephemeral", dir, env, []string{"--ephemeral", "ask", primaryRun, sideQuestion}, 2, "Usage:"},
		{"missing question", dir, env, []string{"ask", primaryRun}, 2, "Usage:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, diag, code := runChild(t, tc.dir, tc.env, tc.args...)
			if code != tc.code || !strings.Contains(diag, tc.want) {
				t.Errorf("status %d, want %d with %q:\n%s", code, tc.code, tc.want, diag)
			}
			if code == 1 && !strings.Contains(diag, "nothing was sent") {
				t.Errorf("refusal does not say nothing was sent:\n%s", diag)
			}
		})
	}

	g.open()
	if _, pdiag, code := primary.wait(t); code != 0 {
		t.Fatalf("primary: status %d:\n%s", code, pdiag)
	}
	_, diag, code := runChild(t, dir, env, "ask", primaryRun, sideQuestion)
	if code != 1 || !strings.Contains(diag, "not active") || !strings.Contains(diag, "nothing was sent") {
		t.Errorf("finished run: status %d:\n%s", code, diag)
	}
	if n := len(requestsWith(p.requests(), sideQuestion)); n != 0 {
		t.Errorf("refusals sent %d requests", n)
	}
}

// TestSideQuestionCancellation interrupts a blocked ask: only the side run
// stops, and the primary then completes.
func TestSideQuestionCancellation(t *testing.T) {
	dir, _ := workspace(t)
	home := shortHome(t)
	g, p := gatedProvider(t, true)
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)

	primary := spawn(t, dir, env, primaryTask)
	primaryRun := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)

	ask := spawn(t, dir, env, "ask", primaryRun, sideQuestion)
	ask.await(t, "side_of="+primaryRun)
	sideRun := field(t, ask.stderr(), "run=")
	ask.until(t, g.side) // the side request is in flight
	if err := ask.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	_, diag, code := ask.wait(t)
	if code != 130 {
		t.Fatalf("ask: status %d, want 130:\n%s", code, diag)
	}
	if last := workLines(t, dir, home, sideRun); last[len(last)-1] != "outcome cancelled" {
		t.Errorf("side outcome %q", last[len(last)-1])
	}
	wantParts(t, workLines(t, dir, home, primaryRun)[0], "live=true")

	g.open()
	out, pdiag, code := primary.wait(t)
	if code != 0 || out != "primary done" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
}

// TestSecondAgentRunInDirectoryIsRefused: while an agent run works in a
// directory, a new prompt, an ephemeral prompt, a continuation of another
// conversation and a handoff there are refused before anything is sent or
// recorded, while ask still works; once the run ends a prompt works again.
func TestSecondAgentRunInDirectoryIsRefused(t *testing.T) {
	dir, _ := workspace(t)
	home := shortHome(t)
	g, p := gatedProvider(t, false)
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	_, diag, code := runChild(t, dir, env, "earlier")
	if code != 0 {
		t.Fatalf("earlier: status %d:\n%s", code, diag)
	}
	earlier := field(t, diag, "conversation=")

	primary := spawn(t, dir, env, primaryTask)
	primaryRun := field(t, primary.await(t, "conversation="), "run=")
	primary.until(t, g.arrived)
	sent := len(p.requests())

	const busy = "callosum: another Callosum agent run is using this directory; wait for it to finish (ask, steer or a follow-up to that run still work); nothing was sent"
	for _, args := range [][]string{
		{"second prompt"},
		{"--ephemeral", "second prompt"},
		{"resume", earlier, "second prompt"},
		{"handoff", earlier, "second prompt"},
	} {
		out, diag, code := runChild(t, dir, env, args...)
		if code != 1 || out != "" || strings.TrimSpace(diag) != busy {
			t.Errorf("%q: status %d stdout %q stderr:\n%s", args, code, out, diag)
		}
	}
	if n := len(p.requests()); n != sent {
		t.Fatalf("refused runs sent %d requests", n-sent)
	}
	if list, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume"); strings.Count(list, "\n") != 2 {
		t.Errorf("refused runs recorded a conversation:\n%s", list)
	}
	if out, diag, code := runChild(t, dir, env, "ask", primaryRun, sideQuestion); code != 0 || out != "side answer" {
		t.Errorf("ask while busy: status %d stdout %q:\n%s", code, out, diag)
	}

	g.open()
	if _, pdiag, code := primary.wait(t); code != 0 {
		t.Fatalf("primary: status %d:\n%s", code, pdiag)
	}
	if out, diag, code := runChild(t, dir, env, "after"); code != 0 || out != "other" {
		t.Errorf("prompt after the run ended: status %d stdout %q:\n%s", code, out, diag)
	}
}

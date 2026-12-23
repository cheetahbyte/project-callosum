//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// tty is the built callosum command running on a pseudo-terminal.
type tty struct {
	t             *testing.T
	master, slave *os.File
	cmd           *exec.Cmd
	mu            sync.Mutex
	out           []byte
	pos           int           // expect has matched output up to here
	changed       chan struct{} // output grew
	exited        chan struct{}
	code          int
}

func openSlave(t *testing.T, name string) *os.File {
	t.Helper()
	slave, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0) //nolint:gosec // The kernel named this pseudo-terminal.
	if err != nil {
		t.Fatal(err)
	}
	return slave
}

// startTTY runs the built callosum command in dir with only env set, on a
// new pseudo-terminal that is its controlling terminal.
func startTTY(t *testing.T, dir string, env []string, args ...string) *tty {
	t.Helper()
	master, slave := openPTY(t)
	p := &tty{t: t, master: master, slave: slave, changed: make(chan struct{}, 1), exited: make(chan struct{})}
	p.cmd = exec.CommandContext(t.Context(), sessionBinary(t), args...) //nolint:gosec // Runs the binary this package built.
	p.cmd.Dir, p.cmd.Env = dir, env
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = slave, slave, slave
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go p.read()
	go func() {
		err := p.cmd.Wait()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			p.code = exit.ExitCode()
		} else if err != nil {
			p.code = -1
		}
		close(p.exited)
	}()
	t.Cleanup(func() {
		select {
		case <-p.exited:
		default:
			_ = p.cmd.Process.Kill()
			<-p.exited
		}
		// Closing the last slave descriptor ends the master's reader.
		_ = p.slave.Close()
		_ = p.master.Close()
	})
	return p
}

func (p *tty) read() {
	buf := make([]byte, 4096)
	for {
		n, err := p.master.Read(buf)
		p.mu.Lock()
		p.out = append(p.out, buf[:n]...)
		p.mu.Unlock()
		select {
		case p.changed <- struct{}{}:
		default:
		}
		if err != nil {
			return
		}
	}
}

func (p *tty) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.out)
}

// expect waits for want to appear after the previous match.
func (p *tty) expect(want string) {
	p.t.Helper()
	deadline := time.After(sessionWait)
	for {
		p.mu.Lock()
		i := bytes.Index(p.out[p.pos:], []byte(want))
		if i >= 0 {
			p.pos += i + len(want)
		}
		p.mu.Unlock()
		if i >= 0 {
			return
		}
		select {
		case <-p.changed:
		case <-deadline:
			p.t.Fatalf("no %q after position %d in output:\n%q", want, p.pos, p.output())
		}
	}
}

func (p *tty) write(s string) {
	p.t.Helper()
	if _, err := p.master.WriteString(s); err != nil {
		p.t.Fatal(err)
	}
}

// exit waits for the process to exit and returns its status.
func (p *tty) exit() int {
	p.t.Helper()
	select {
	case <-p.exited:
		return p.code
	case <-time.After(sessionWait):
		p.t.Fatalf("callosum did not exit; output:\n%q", p.output())
		return -1
	}
}

// echo reports whether the terminal echoes input.
func (p *tty) echo() bool {
	p.t.Helper()
	tios, err := unix.IoctlGetTermios(int(p.settings().Fd()), getTermios)
	if err != nil {
		p.t.Fatal(err)
	}
	return tios.Lflag&unix.ECHO != 0
}

func TestNoArgumentsOnTerminalStartsSession(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("hello back") })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect("callosum · ")
	term.expect(" · /help lists commands")
	term.expect("new > ")
	term.write("hello\n")
	p.next(0)
	term.expect("hello back")
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\n")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := p.latest(); !slices.Equal(got, []string{"hello"}) {
		t.Fatalf("turn sent as %q", got)
	}
	if out := term.output(); strings.Contains(out, "Usage:") || strings.Contains(out, "no tools") || strings.Contains(out, "warning") {
		t.Fatalf("usage, access or a warning printed:\n%q", out)
	}
	p.mu.Lock()
	reqs := slices.Clone(p.reqs)
	p.mu.Unlock()
	if len(reqs) != 1 || len(reqs[0].Tools) == 0 {
		t.Fatalf("expected one request with coding tools, got %d requests", len(reqs))
	}
}

// TestToolFlagOnTerminalIsUsageError: the session takes no tool flag, so
// one leaves the command line to the command, which needs a prompt.
func TestToolFlagOnTerminalIsUsageError(t *testing.T) {
	for _, flag := range []string{"--read-only", "--allow-write", "--allow-native"} {
		t.Run(flag, func(t *testing.T) {
			p := newProvider(t, func(_ int, s *liveStream) { s.answer("unused") })
			term := startTTY(t, t.TempDir(), p.env(t, "NO_COLOR=1"), flag)
			term.expect("Usage: callosum")
			if code := term.exit(); code != 2 || p.count() != 0 {
				t.Fatalf("exit %d, %d requests", code, p.count())
			}
			if strings.Contains(term.output(), " > ") {
				t.Fatalf("a session started:\n%q", term.output())
			}
		})
	}
}

func TestHelpOnTerminalPrintsUsage(t *testing.T) {
	term := startTTY(t, t.TempDir(), []string{}, "--help")
	term.expect("Usage: callosum")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(term.output(), " > ") {
		t.Fatalf("a session started:\n%q", term.output())
	}
}

func TestNoArgumentsWithStdoutPipedPrintsUsage(t *testing.T) {
	master, slave := openPTY(t)
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	cmd := exec.CommandContext(t.Context(), sessionBinary(t)) //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = t.TempDir(), []string{}
	var out, diag bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, &out, &diag
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: stdout %q, stderr %q", err, out.String(), diag.String())
	}
	if !strings.HasPrefix(out.String(), "Usage: callosum") || diag.Len() != 0 {
		t.Fatalf("stdout %q, stderr %q", out.String(), diag.String())
	}
}

func TestCtrlCInterruptsRunAndConversationContinues(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) {
		if n == 0 {
			s.text("partial answer")
			s.block()
			return
		}
		s.answer("resumed")
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect("new > ")
	term.write("first question\n")
	p.next(0)
	term.expect("partial answer\r\nworking ") // answer and status have separate rows
	if term.echo() {
		t.Error("input is echoed while the run works")
	}
	term.write("\x03")
	term.expect("interrupting")
	term.expect("cancelled · ")
	term.expect("run ")
	term.expect(" > ")
	if term.echo() {
		t.Error("kernel echo is enabled while the editor still owns input")
	}
	term.write("second\n")
	p.next(1)
	term.expect("resumed")
	term.expect("completed · ")
	msgs := p.latest()
	if len(msgs) != 3 || msgs[0] != "first question" || !strings.Contains(msgs[1], "partial answer") || msgs[2] != "second" {
		t.Fatalf("the next prompt did not continue the conversation: %q", msgs)
	}
	term.expect(" > ")
	term.write("\x04")
	if code := term.exit(); code != 0 {
		t.Fatalf("Ctrl-D exited %d", code)
	}
	if !term.echo() {
		t.Error("echo was not restored")
	}
	if out := term.output(); strings.Contains(out, "\x1b[2m") {
		t.Errorf("NO_COLOR output is dimmed:\n%q", out)
	}
}

func TestDraftTypedDuringRunSurvivesCompletion(t *testing.T) {
	release := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		if n == 0 {
			s.text("working")
			select {
			case <-release:
			case <-s.r.Context().Done():
				return
			}
		}
		s.answer(" done")
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect(" > ")
	term.write("first\n")
	p.next(0)
	term.expect("working")
	term.write("typed during run")
	term.expect("question about the work (does not change it) > typed during run")
	close(release)
	term.expect("completed · ")
	term.expect(" > typed during run")
	if p.count() != 1 {
		t.Fatalf("draft submitted without Enter: %d requests", p.count())
	}
	term.write("\r")
	p.next(1)
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\n")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := p.latest(); got[len(got)-1] != "typed during run" || p.count() != 2 {
		t.Fatalf("draft was not sent as the next turn: %q, %d requests", got, p.count())
	}
}

func TestTerminalFollowUpAndSteering(t *testing.T) {
	followUpAndSteering(t)
}

// TestTerminalLimitsLeaveFollowUpAndSteeringAlone: limits given at launch
// reach the ordinary turn, but a contextual question during it and /steer
// take none of them, which the runtime would refuse.
func TestTerminalLimitsLeaveFollowUpAndSteeringAlone(t *testing.T) {
	followUpAndSteering(t, "--max-requests", "2", "--max-calls", "1", "--timeout", "5m")
}

// followUpAndSteering asks a question during a session's working turn,
// steers that turn and checks what each run sent.
func followUpAndSteering(t *testing.T, args ...string) {
	t.Helper()
	const prompt = "primary objective"
	const question = "how is the work going?"
	const correction = "make the answer shorter"
	release := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		switch n {
		case 0:
			s.text("working on it")
			select {
			case <-release:
			case <-t.Context().Done():
				return
			case <-s.r.Context().Done():
				return
			}
			s.settle("stop", "")
		case 1:
			s.answer("separate answer")
		default:
			s.answer("revised answer")
		}
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env, args...)
	term.expect("new > ")
	term.write(prompt + "\r")
	p.next(0)
	term.expect("working on it\r\nworking ")
	term.write(question + "\r")
	p.next(1)
	term.expect("answer to the question")
	term.expect("separate answer")
	term.expect("question completed · ")
	p.mu.Lock()
	primary, side := p.reqs[0], p.reqs[1]
	p.mu.Unlock()
	if len(primary.Tools) == 0 || len(side.Tools) != 0 {
		t.Fatalf("primary offered %d tools, follow-up offered %d", len(primary.Tools), len(side.Tools))
	}
	if len(side.Messages) != 1 || len(side.Messages[0].Blocks) != 2 ||
		!strings.Contains(side.Messages[0].Blocks[0].Text, "objective: "+prompt) || side.Messages[0].Blocks[1].Text != question {
		t.Fatalf("missing contextual follow-up: %+v", side.Messages)
	}
	term.write("/steer " + correction + "\r")
	term.expect("steering=")
	term.expect("state=pending")
	if p.count() != 2 {
		t.Fatalf("steering itself dispatched a model request: %d requests", p.count())
	}
	close(release)
	p.next(2)
	term.expect("revised answer")
	term.expect("completed · ")
	term.expect(" > ")
	msgs := strings.Join(p.latest(), "\n")
	if !strings.Contains(msgs, correction) || strings.Contains(msgs, question) || strings.Contains(msgs, "separate answer") {
		t.Fatalf("wrong context after steering: %q", msgs)
	}
	term.write("/quit\r")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestCtrlCAtIdlePromptDoesNotExit(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("unused") })
	term := startTTY(t, t.TempDir(), p.env(t))
	prompt := "new\x1b[0m > " // dimmed: NO_COLOR is not set
	term.expect(prompt)
	term.write("\x03")
	term.expect("Ctrl-D or /quit exits")
	term.expect(prompt)
	term.write("/quit\n")
	if code := term.exit(); code != 0 || p.count() != 0 {
		t.Fatalf("exit %d, %d requests", code, p.count())
	}
}

func TestTerminationDuringRunRestoresTerminal(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) {
		s.text("partial")
		s.block()
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect(" > ")
	term.write("work\n")
	p.next(0)
	term.expect("partial")
	if term.echo() {
		t.Fatal("input is echoed while the run works")
	}
	if err := term.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := term.exit(); code != 128+int(syscall.SIGTERM) {
		t.Fatalf("exit %d", code)
	}
	if !term.echo() {
		t.Error("echo was not restored")
	}
}

func TestResumeInTerminal(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"noted", "again"}[n]) })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	id, run := saved(t, dir, env, "remember me")
	p.next(0)

	term := startTTY(t, dir, env)
	term.expect("new > ")
	term.write("/resume\n")
	term.expect(id)
	term.expect(" > ")
	term.write("/history " + run + "\n")
	term.expect("run " + run + " conversation=" + id)
	term.expect(" > ")
	term.write("/resume " + id + "\n")
	term.expect("user: remember me")
	term.expect(id[:6] + " > ")
	term.write("follow\n")
	p.next(1)
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\n")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := p.latest(); !slices.Equal(got, []string{"remember me", "noted", "follow"}) {
		t.Fatalf("follow-up sent as %q", got)
	}

	started := startTTY(t, dir, env, "--resume", id)
	started.expect("user: remember me")
	started.expect("assistant [completed]: again")
	started.expect(id[:6] + " > ")
	started.write("/quit\n")
	if code := started.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}

	unknown := startTTY(t, dir, env, "--resume", "no-such-conversation")
	if code := unknown.exit(); code == 0 || strings.Contains(unknown.output(), " > ") {
		t.Fatalf("unknown --resume: exit %d, output %q", code, unknown.output())
	}
}

// TestTerminalLimitsBoundEveryOrdinaryTurn: limits given at launch are
// shown and reach the first turn and the turn that continues it: --timeout
// ends each whose model does not answer.
func TestTerminalLimitsBoundEveryOrdinaryTurn(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.block() })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env, "--max-requests", "1", "--max-calls", "1", "--timeout", "2s")
	term.expect(" · --timeout 2s --max-requests 1 --max-calls 1 · /help lists commands")
	for i, prompt := range []string{"first", "second"} {
		term.expect(" > ")
		term.write(prompt + "\r")
		p.next(i)
		term.expect("did not finish before its deadline")
		term.expect("failed · ")
	}
	term.expect(" > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 || p.count() != 2 {
		t.Fatalf("exit %d, %d requests", code, p.count())
	}
	if got := p.latest(); !slices.Contains(got, "first") || got[len(got)-1] != "second" {
		t.Fatalf("second turn did not continue the conversation: %q", got)
	}
}

// TestTerminalTimeoutBoundsOrdinaryTurn: --timeout given at launch ends a
// turn whose model does not answer, without Ctrl-C, and the session goes on.
func TestTerminalTimeoutBoundsOrdinaryTurn(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) {
		if n == 0 {
			s.block()
			return
		}
		s.answer("in time")
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env, "--timeout", "2s")
	term.expect(" · --timeout 2s · /help lists commands")
	term.expect(" > ")
	start := time.Now()
	term.write("slow\r")
	p.next(0)
	term.expect("did not finish before its deadline")
	term.expect("failed · ")
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("turn ended after %s", elapsed)
	}
	term.expect(" > ")
	term.write("again\r")
	p.next(1)
	term.expect("in time")
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

// TestContextAndHandoffInTerminal: in editor mode /context shows the
// current conversation's context, /handoff starts a new conversation from
// it, and a second /handoff while that run works is given back unsent.
func TestContextAndHandoffInTerminal(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"noted", "handed"}[n]) })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	id, _ := saved(t, dir, env, "remember me")
	p.next(0)

	term := startTTY(t, dir, env, "--resume", id)
	term.expect(id[:6] + " > ")
	term.write("/context\r")
	term.expect("conversation=" + id + " context_bytes=")
	term.expect("turn=1 outcome=completed bytes=")
	term.write("/handoff carry on\r")
	p.next(1)
	term.write("/handoff again\r")
	term.expect("/handoff waits until nothing is in flight")
	term.expect("completed · ")
	// The refused line was given back to the editor; Ctrl-C clears it.
	term.write("\x03")
	term.expect("draft cleared")
	term.write("/quit\r")
	if code := term.exit(); code != 0 || p.count() != 2 {
		t.Fatalf("exit %d, %d requests", code, p.count())
	}
	got := p.latest()
	if len(got) != 1 || !strings.HasPrefix(got[0], "[Callosum handoff record of conversation "+id) || !strings.HasSuffix(got[0], "carry on") {
		t.Fatalf("handoff sent %q", got)
	}
}

// takeover is model text that would set the title, write the clipboard
// and clear the screen if a terminal obeyed it.
const takeover = "before \x1b]0;owned\x07\x1b]52;c;ZXZpbA==\x07\x1b[2J after"

// TestModelTextCannotControlTheTerminal: on a terminal, control sequences
// in an answer are shown as text, in the session and for a prompt.
func TestModelTextCannotControlTheTerminal(t *testing.T) {
	const shown = "before ^[]0;owned^G^[]52;c;ZXZpbA==^G^[[2J after"
	p := newProvider(t, func(_ int, s *liveStream) { s.answer(takeover) })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect(" > ")
	term.write("hi\r")
	p.next(0)
	term.expect(shown)
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}

	prompt := startTTY(t, dir, env, "--", "hi")
	p.next(1)
	prompt.expect(shown)
	if code := prompt.exit(); code != 0 {
		t.Fatalf("prompt exit %d", code)
	}
	for _, out := range []string{term.output(), prompt.output()} {
		if strings.Contains(out, "\x1b]") || strings.Contains(out, "\x07") || strings.Contains(out, "\x1b[2J") {
			t.Fatalf("a control sequence reached the terminal:\n%q", out)
		}
	}
}

// TestPipedPromptKeepsModelTextAsSent: a pipe is data, not a display, so
// the answer reaches it byte for byte.
func TestPipedPromptKeepsModelTextAsSent(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer(takeover) })
	dir, env := t.TempDir(), p.env(t)
	startSessionHost(t, dir, env)
	out, diag, code := runPiped(t, dir, env, "", "--", "hi")
	if code != 0 || out != takeover {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

// TestTerminalShowsHowShellCommandsEnded: a failing check, its passing
// retest and a command that reaches its timeout each leave a different
// tool line, from the runtime's typed result, on a pseudo-terminal. The
// commands are shell builtins run in a temporary workspace.
func TestTerminalShowsHowShellCommandsEnded(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) {
		switch n {
		case 0:
			s.line(`{"done":true,"message":` + calls("", callBlock("fail", "shell", `{"command":"exit 1"}`)) + `}`)
		case 1:
			s.line(`{"done":true,"message":` + calls("", callBlock("pass", "shell", `{"command":"exit 0"}`)) + `}`)
		case 2:
			s.line(`{"done":true,"message":` + calls("", callBlock("slow", "shell", `{"command":"while :; do :; done","timeout_seconds":1}`)) + `}`)
		default:
			s.answer("checked")
		}
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect(" > ")
	term.write("check it\r")
	term.expect("· tool shell exit 1\r\n")
	term.expect("· tool shell exit 0\r\n")
	term.expect("· tool shell timeout\r\n")
	term.expect("checked")
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if out := term.output(); strings.Contains(out, "tool shell ok") {
		t.Fatalf("a shell line hides how its command ended:\n%q", out)
	}
}

// A pending side question and an unsubmitted draft remain distinct from the
// working run when the user interrupts it from the real terminal.
func TestCtrlCKeepsDraftWhileCancellingPendingQuestion(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) {
		if n < 2 {
			s.text("waiting")
			s.block()
			return
		}
		s.answer("continued")
	})
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect("new > ")
	term.write("primary\r")
	p.next(0)
	term.expect("waiting")
	term.write("question?\r")
	p.next(1)
	term.expect("1 question pending")
	term.write("unsent correction")
	term.expect("question about the work (does not change it) > unsent correction")
	term.write("\x03")
	term.expect("interrupting the run")
	// Either cancellation can finish first; wait for both before submitting.
	term.expect("cancelled · ")
	term.expect("cancelled · ")
	term.expect(" > unsent correction")
	if p.count() != 2 {
		t.Fatalf("draft submitted during cancellation: %d requests", p.count())
	}
	term.write("\r")
	p.next(2)
	term.expect("continued")
	term.expect("completed · ")
	term.expect(" > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 || !term.echo() {
		t.Fatalf("exit %d, terminal echo restored: %v", code, term.echo())
	}
	if got := p.latest(); got[len(got)-1] != "unsent correction" {
		t.Fatalf("restored draft sent as %q", got)
	}
}

func TestTerminalSlashCompletionFillsWithoutDispatch(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("unexpected") })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	term := startTTY(t, dir, env)
	term.expect("new > ")
	term.write("/pw")
	term.expect("> /pwd")
	term.write("\t")
	term.expect("new > /pwd")
	term.write("\r")
	term.expect(">> command: /pwd")
	term.expect("workspace ")
	term.write("\x04")
	if code := term.exit(); code != 0 || p.count() != 0 {
		t.Fatalf("exit %d, %d model requests", code, p.count())
	}
}

func TestTerminalResumePickerAndSearchPreserveDraft(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer marker") })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	startSessionHost(t, dir, env)
	id, _ := saved(t, dir, env, "saved prompt")
	term := startTTY(t, dir, env)
	term.expect("new > ")
	term.write("/pick resume\r")
	term.expect("> " + id)
	term.write("\r")
	term.expect("user: saved prompt")
	term.expect(id[:6] + " > ")
	term.write("unfinished draft")
	term.expect("unfinished draft")
	term.write("\x12")
	term.expect("Search transcript > ")
	term.write("saved prompt")
	term.expect("> user: saved prompt")
	term.write("\r")
	term.expect("match: user: saved prompt")
	term.expect(id[:6] + " > unfinished draft")
	term.write("\x15/quit\r")
	if code := term.exit(); code != 0 || p.count() != 1 {
		t.Fatalf("exit %d, %d model requests", code, p.count())
	}
}

func TestTerminalModelPickerKeepsPartialCatalog(t *testing.T) {
	srv := pickerCatalogServer(t)
	defer srv.Close()
	term := startTTY(t, t.TempDir(), []string{
		"SOMA_URL=" + srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=good", "SOMA_MODEL=original",
		"CALLOSUM_HOME=" + t.TempDir(), "TERM=xterm-256color", "NO_COLOR=1",
	})
	term.expect("new > ")
	term.write("/pick model\r")
	term.expect("Picker data incomplete:")
	term.expect("> good/vendor/model")
	term.write("\r")
	term.expect("model good/vendor/model · for the next turn")
	term.expect("new > ")
	term.write("/quit\r")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

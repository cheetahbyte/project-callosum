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

// tty is callosum-tui running on a pseudo-terminal.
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

// startTUI runs callosum-tui in dir with only env set, on a new
// pseudo-terminal that is its controlling terminal.
func startTUI(t *testing.T, dir string, env []string, args ...string) *tty {
	t.Helper()
	master, slave := openPTY(t)
	p := &tty{t: t, master: master, slave: slave, changed: make(chan struct{}, 1), exited: make(chan struct{})}
	p.cmd = exec.CommandContext(t.Context(), tuiBin, args...) //nolint:gosec // Runs the binary this package built.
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
	deadline := time.After(wait)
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
	case <-time.After(wait):
		p.t.Fatalf("callosum-tui did not exit; output:\n%q", p.output())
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

func TestCtrlCInterruptsRunAndConversationContinues(t *testing.T) {
	p := newProvider(t, func(n int, s *stream) {
		if n == 0 {
			s.text("partial answer")
			s.block()
			return
		}
		s.answer("resumed")
	})
	term := startTUI(t, t.TempDir(), p.env(t, "NO_COLOR=1"))
	term.expect("(no tools) new > ")
	term.write("first question\n")
	p.next(0)
	term.expect("working 0s")
	term.expect("\r\x1b[2Kpartial answer") // the status is erased before text
	if term.echo() {
		t.Error("input is echoed while the run works")
	}
	term.write("\x03")
	term.expect("interrupting")
	term.expect("cancelled · ")
	term.expect("run ")
	term.expect(" > ")
	if !term.echo() {
		t.Error("input is not echoed at the prompt after a run")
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

func TestInputTypedDuringRunIsDiscarded(t *testing.T) {
	release := make(chan struct{})
	p := newProvider(t, func(n int, s *stream) {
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
	term := startTUI(t, t.TempDir(), p.env(t, "NO_COLOR=1"))
	term.expect(" > ")
	term.write("first\n")
	p.next(0)
	term.expect("working")
	term.write("typed during run\n")
	close(release)
	term.expect("completed · ")
	term.expect(" > ")
	term.write("second\n")
	p.next(1)
	term.expect("completed · ")
	term.expect(" > ") // input typed before the prompt returns is discarded
	term.write("/quit\n")
	if code := term.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := p.latest(); got[len(got)-1] != "second" || p.count() != 2 {
		t.Fatalf("typed input was sent: %q, %d requests", got, p.count())
	}
	if strings.Contains(term.output(), "typed during run") {
		t.Fatalf("typed input was echoed:\n%q", term.output())
	}
}

func TestCtrlCAtIdlePromptDoesNotExit(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.answer("unused") })
	term := startTUI(t, t.TempDir(), p.env(t))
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
	p := newProvider(t, func(_ int, s *stream) {
		s.text("partial")
		s.block()
	})
	term := startTUI(t, t.TempDir(), p.env(t, "NO_COLOR=1"))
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

// saved starts a conversation with the callosum command itself and
// returns its conversation and run IDs.
func saved(t *testing.T, dir string, env []string, prompt string) (conversation, run string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), callosumBin, "--", prompt) //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = dir, env
	var diag bytes.Buffer
	cmd.Stderr = &diag
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, diag.String())
	}
	_, rest, ok := strings.Cut(diag.String(), "conversation=")
	if !ok {
		t.Fatalf("no conversation in %q", diag.String())
	}
	f := strings.Fields(rest)
	return f[0], strings.TrimPrefix(f[1], "run=")
}

func TestResumeInTerminal(t *testing.T) {
	p := newProvider(t, func(n int, s *stream) { s.answer([]string{"noted", "again"}[n]) })
	dir, env := t.TempDir(), p.env(t, "NO_COLOR=1")
	id, run := saved(t, dir, env, "remember me")
	p.next(0)

	term := startTUI(t, dir, env)
	term.expect("(no tools) new > ")
	term.write("/resume\n")
	term.expect(id)
	term.expect(" > ")
	term.write("/history " + run + "\n")
	term.expect("run " + run + " conversation=" + id)
	term.expect(" > ")
	term.write("/resume " + id + "\n")
	term.expect("user: remember me")
	term.expect("(no tools) " + id[:6] + " > ")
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

	started := startTUI(t, dir, env, "--resume", id)
	started.expect("user: remember me")
	started.expect("assistant [completed]: again")
	started.expect(id[:6] + " > ")
	started.write("/quit\n")
	if code := started.exit(); code != 0 {
		t.Fatalf("exit %d", code)
	}

	unknown := startTUI(t, dir, env, "--resume", "no-such-conversation")
	if code := unknown.exit(); code == 0 || strings.Contains(unknown.output(), " > ") {
		t.Fatalf("unknown --resume: exit %d, output %q", code, unknown.output())
	}
}

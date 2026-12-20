package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// DefaultGrace is how long a cancelled command may take to stop before it
// is killed.
const DefaultGrace = 10 * time.Second

// CLI is a Transport that runs the callosum binary once per turn.
type CLI struct {
	Path  string
	Grace time.Duration // zero means DefaultGrace
}

// ErrUnsendable means the turn was refused before dispatch.
var ErrUnsendable = errors.New("the message could not be sent")

// turnArgs builds the command line for t. It never adds a tool flag: the
// terminal sets no permissions of its own (see the interactive terminal
// specification), so a turn gets what the command gives a run without one.
// The command parses a subcommand name as a subcommand unless "--" is its
// first argument, so such a prompt cannot follow a limit flag in a new
// conversation. A follow-up's prompt comes after the conversation ID,
// where flags are no longer parsed; it takes no limit flags.
func turnArgs(t Turn) ([]string, error) {
	if t.FollowUpRun != "" {
		return []string{"--live-follow-up", t.FollowUpRun, "resume", t.Conversation, t.Prompt}, nil
	}
	args := t.Budget.flags()
	if t.Conversation != "" {
		return append(args, "resume", t.Conversation, t.Prompt), nil
	}
	switch t.Prompt {
	case "resume", "history", "ask", "steer", "handoff":
		if len(args) > 0 {
			return nil, fmt.Errorf("the command reads a first prompt %q after a limit flag as a subcommand; rephrase it: %w", t.Prompt, ErrUnsendable)
		}
	}
	return append(args, "--", t.Prompt), nil
}

// command runs the binary with args in dir. With Env nil, exec also sets
// PWD to dir, so the command resolves the same workspace path.
func (c *CLI) command(ctx context.Context, dir string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Path, args...) //nolint:gosec // Runs the callosum binary the user chose, with the user's own prompt.
	cmd.Dir = dir
	cmd.SysProcAttr = ownGroup()
	// Ctrl-C reaches only the terminal's process group; forward it as the
	// one-shot command would receive it, then kill after the grace period.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = c.Grace
	if cmd.WaitDelay <= 0 {
		cmd.WaitDelay = DefaultGrace
	}
	return cmd
}

// chunk is output from the command; err is true for stderr.
type chunk struct {
	err  bool
	data []byte
}

type chunkWriter struct {
	err bool
	ch  chan<- chunk
}

func (w chunkWriter) Write(p []byte) (int, error) {
	w.ch <- chunk{w.err, append([]byte(nil), p...)}
	return len(p), nil
}

// Send implements Transport.
func (c *CLI) Send(ctx context.Context, turn Turn, observe func(Event)) (Result, error) {
	args, err := turnArgs(turn)
	if err != nil {
		return Result{}, err
	}
	cmd := c.command(ctx, turn.Workspace, args)
	chunks := make(chan chunk)
	cmd.Stdout = chunkWriter{false, chunks}
	cmd.Stderr = chunkWriter{true, chunks}
	if err = cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("cannot start %s: %w", c.Path, err)
	}
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(chunks)
	}()
	p := parser{observe: observe}
	for ch := range chunks {
		if ch.err {
			p.diagnostics(ch.data)
		} else {
			p.text(ch.data)
		}
	}
	p.flush()
	if cmd.ProcessState == nil {
		return p.res, fmt.Errorf("callosum did not run: %w", waitErr)
	}
	p.res.ExitCode = cmd.ProcessState.ExitCode()
	if turn.FollowUpRun != "" && p.res.Run == "" && p.refused {
		return p.res, ErrUnsendable
	}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL && ctx.Err() != nil {
		p.res.Killed = true
	}
	return p.res, nil
}

// Inspect implements Transport.
func (c *CLI) Inspect(ctx context.Context, workspace string, out, diag io.Writer, args ...string) error {
	cmd := c.command(ctx, workspace, args)
	cmd.Stdout, cmd.Stderr = out, diag
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Errorf("callosum %s exited with status %d", args[0], exit.ExitCode())
	}
	if err != nil {
		return fmt.Errorf("cannot run %s: %w", c.Path, err)
	}
	return nil
}

// parser turns the command's output into events and its result.
type parser struct {
	observe func(Event)
	res     Result
	pending []byte // stdout bytes ending in an incomplete UTF-8 sequence
	line    []byte // stderr bytes of an unfinished line
	refused bool   // command explicitly reported that nothing was sent
}

func (p *parser) text(b []byte) {
	p.pending = append(p.pending, b...)
	n := wholeRunes(p.pending)
	if n > 0 {
		p.observe(Event{Kind: EventText, Text: string(p.pending[:n])})
		p.pending = append(p.pending[:0], p.pending[n:]...)
	}
}

// wholeRunes returns the length of b without a trailing incomplete UTF-8
// sequence, so that a character split across reads is shown whole.
func wholeRunes(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return len(b)
			}
			return i
		}
	}
	return len(b)
}

func (p *parser) diagnostics(b []byte) {
	p.line = append(p.line, b...)
	for {
		i := bytes.IndexByte(p.line, '\n')
		if i < 0 {
			return
		}
		p.diagnostic(string(p.line[:i]))
		p.line = p.line[i+1:]
	}
}

func (p *parser) flush() {
	if len(p.pending) > 0 {
		p.observe(Event{Kind: EventText, Text: string(p.pending)})
		p.pending = nil
	}
	if len(p.line) > 0 {
		p.diagnostic(string(p.line))
		p.line = nil
	}
}

// diagnostic interprets one stderr line of the command. Anything it does
// not recognize is a notice.
func (p *parser) diagnostic(line string) {
	if strings.HasPrefix(line, "callosum: ") && strings.HasSuffix(line, "; nothing was sent") {
		p.refused = true
	}
	keys, kv, ok := pairs(line)
	if !ok {
		p.observe(Event{Kind: EventNotice, Text: line})
		return
	}
	switch {
	case keys[0] == "conversation":
		p.res.Conversation, p.res.Run = kv["conversation"], kv["run"]
		p.observe(Event{Kind: EventProgress, Conversation: kv["conversation"], Run: kv["run"]})
	case keys[0] == "run" && kv["outcome"] != "":
		p.res.Run, p.res.Outcome, p.res.Elapsed = kv["run"], kv["outcome"], kv["elapsed"]
		p.res.Tokens = "unknown"
		if in, out := kv["input_tokens"], kv["output_tokens"]; in != "" && out != "" {
			p.res.Tokens = in + " in, " + out + " out"
		}
	case keys[0] == "run":
		p.observe(Event{Kind: EventProgress, Run: kv["run"]})
	case keys[0] == "request" && kv["tool"] != "":
		p.observe(Event{Kind: EventProgress, Tool: kv["tool"], Outcome: kv["outcome"]})
	case keys[0] == "request" && kv["number"] != "":
		n, _ := strconv.Atoi(kv["number"])
		p.observe(Event{Kind: EventProgress, Request: n})
	case keys[0] == "state":
		p.observe(Event{Kind: EventProgress, State: kv["state"]})
	case keys[0] == "follows":
		p.observe(Event{Kind: EventProgress})
	default:
		p.observe(Event{Kind: EventNotice, Text: line})
	}
}

// pairs parses a line of key=value fields, where a value may be a Go
// quoted string. ok is false for any other line.
func pairs(line string) (keys []string, kv map[string]string, ok bool) {
	kv = map[string]string{}
	rest := strings.TrimSpace(line)
	for rest != "" {
		key, value, found := strings.Cut(rest, "=")
		if !found || key == "" || strings.ContainsAny(key, " \t\"") {
			return nil, nil, false
		}
		if strings.HasPrefix(value, `"`) {
			quoted, err := strconv.QuotedPrefix(value)
			if err != nil {
				return nil, nil, false
			}
			rest = value[len(quoted):]
			if rest != "" && rest[0] != ' ' {
				return nil, nil, false
			}
			value, _ = strconv.Unquote(quoted)
		} else {
			value, rest, _ = strings.Cut(value, " ")
		}
		keys = append(keys, key)
		kv[key] = value
		rest = strings.TrimLeft(rest, " ")
	}
	return keys, kv, len(keys) > 0
}

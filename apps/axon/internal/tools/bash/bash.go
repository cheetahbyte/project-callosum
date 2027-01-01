// Package bash implements the Bash command tool and its process execution support.
package bash

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

func init() { tools.Register(tool{}) }

var description = fmt.Sprintf(`Run bash in the working directory for git, builds, tests or networking. Use bash to read or create text files and list directories. Prefer edit for replacements, grep/find for search and image for images. Web: "$AXON_BIN" search "query" or "$AXON_BIN" fetch [--render] URL for Markdown (--render sends URLs to Cloudflare; only on explicit request).
Returns stdout, stderr and exit status; truncation keeps both ends (%d lines or %dKB) and saves full output. After bash.backgroundAfter (default %ds), returns a background ID and log path; exit notifies you. Cancel with task_stop.
In interactive sessions, start long test suites, builds, and checks with run_in_background as soon as the relevant edits are complete. Do independent work while they run. For required plan evidence, run in the foreground with to_background_after: 0. Report on notification: wait for a successful exit before claiming verification passed, and rerun affected checks after relevant changes. For servers/watchers use run_in_background with timeout 0.`, truncate.MaxLines, truncate.MaxBytes/1024, defaultAfterSeconds)

var schema = fmt.Sprintf(`{
  "type": "object",
  "properties": {
    "command": {"type": "string", "description": "Shell command to execute"},
    "description": {"type": "string", "description": "Short background job label"},
    "timeout": {"type": "number", "description": "Seconds including background time. Default %d, max %d; 0 disables."},
    "run_in_background": {"type": "boolean", "description": "Start in background; return ID immediately."},
    "to_background_after": {"type": "number", "description": "Omit even for long timeouts unless requested. Seconds before backgrounding; 0 stays foreground."}
  },
  "required": ["command"]
}`, defaultTimeoutSeconds, maxTimeout)

const (
	defaultTimeoutSeconds = 120
	maxTimeout            = 600
	defaultAfterSeconds   = 30
	maxTimeoutSeconds     = 2147483.647 // the largest timer the shell's callers accept
)

const noBackground = "Background commands are not available here; run it in the foreground (timeout 0 disables the timeout)."

// exitGrace is how long output may stay quiet after the shell exits before
// the call returns, so a background child holding the pipe cannot block it.
const exitGrace = 100 * time.Millisecond

type args struct {
	Command           string   `json:"command"`
	Description       string   `json:"description"`
	Timeout           *float64 `json:"timeout"`
	RunInBackground   bool     `json:"run_in_background"`
	ToBackgroundAfter *float64 `json:"to_background_after"`
}

// call is a validated bash tool call. A zero timeout or after means none.
type call struct {
	command     string
	description string
	timeout     float64 // seconds
	background  bool
	after       float64 // seconds
}

func parseCall(raw json.RawMessage, s core.BashSettings) (call, error) {
	var a args
	if err := json.Unmarshal(raw, &a); err != nil {
		return call{}, fmt.Errorf("bash tool input is invalid: %w", err)
	}
	c := call{command: a.Command, description: a.Description, timeout: defaultTimeoutSeconds, background: a.RunInBackground, after: backgroundAfter(s)}
	if a.Timeout != nil {
		t := *a.Timeout
		if !finite(t) || t < 0 {
			return call{}, fmt.Errorf("invalid timeout: must be a finite number of seconds, 0 for none")
		}
		if t > maxTimeout {
			return call{}, fmt.Errorf("invalid timeout: maximum is %d seconds; 0 disables the timeout", maxTimeout)
		}
		c.timeout = t
	}
	if a.ToBackgroundAfter != nil {
		t := *a.ToBackgroundAfter
		if !finite(t) || t < 0 {
			return call{}, fmt.Errorf("invalid to_background_after: must be a finite number of seconds, 0 to stay in the foreground")
		}
		c.after = t
	}
	return c, nil
}

// backgroundAfter is the bash.backgroundAfter setting in seconds.
func backgroundAfter(s core.BashSettings) float64 {
	if v := s.BackgroundAfter; v != nil && finite(*v) && *v >= 0 {
		return *v
	}
	return defaultAfterSeconds
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func seconds(s float64) time.Duration {
	return time.Duration(min(s, maxTimeoutSeconds) * float64(time.Second))
}

func formatSeconds(s float64) string { return strconv.FormatFloat(s, 'f', -1, 64) }

type tool struct{}

func (tool) Spec() core.ToolSpec {
	return core.ToolSpec{Name: "bash", Description: description, Schema: json.RawMessage(schema)}
}

func (tool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	c, err := parseCall(raw, env.Bash)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	if ctx.Err() != nil {
		return core.ErrorResult("Command aborted")
	}
	if info, err := os.Stat(env.Cwd); err != nil || !info.IsDir() {
		return core.ErrorResult(fmt.Sprintf("Working directory does not exist: %s\nCannot execute bash commands.", env.Cwd))
	}
	spec := core.JobSpec{Command: c.command, Description: c.description, Dir: env.Cwd, Timeout: seconds(c.timeout)}
	if env.Jobs != nil {
		spec.Started = func() func(core.Outcome) { return launched(ctx, env, c.command) }
	}
	if c.background {
		if env.Jobs == nil {
			return core.ErrorResult(noBackground)
		}
		info, err := env.Jobs.Start(spec)
		if err != nil {
			return core.ErrorResult(err.Error())
		}
		return core.TextResult(startedText(info, c))
	}
	var p *parser
	if env.Bash.Compress == nil || *env.Bash.Compress {
		if found, ok := parserFor(c.command); ok {
			p = &found
		}
	}
	var res ExecResult
	if env.Jobs == nil {
		res = run(ctx, env, c.command, spec.Timeout, p)
		if res.Err != nil {
			return core.ErrorResult(res.Err.Error())
		}
	} else {
		out := newOutput(env.Blobs)
		spec.Log, spec.LogPath = out, out.logPath()
		info, end, detached, err := env.Jobs.Run(ctx, spec, seconds(c.after))
		if err != nil {
			out.finish(0, nil)
			return core.ErrorResult(err.Error())
		}
		if detached {
			return core.TextResult(detachedText(info, c, time.Now()))
		}
		res = complete(out, end, p)
	}
	r := result(res, c.timeout)
	r.Compress = res.Compress
	if res.Outcome.Kind != "" {
		r.Outcome = &res.Outcome
	}
	return r
}

func outputNote(path string) string {
	if path == "" {
		return "Its output could not be saved."
	}
	return "Its output goes to " + path + "; read it with bash."
}

// startedText is the result of run_in_background.
func startedText(info core.JobInfo, c call) string {
	s := fmt.Sprintf("Started %s in %s. %s A message arrives when it exits; task_stop stops it.", info.ID, info.Cwd, outputNote(info.LogPath))
	if c.timeout > 0 {
		s += fmt.Sprintf(" It is stopped at its %s-second timeout; a server or watcher needs timeout 0.", formatSeconds(c.timeout))
	}
	return s
}

// detachedText is the result of a command that moved to the background.
func detachedText(info core.JobInfo, c call, now time.Time) string {
	s := fmt.Sprintf("Still running after %s seconds, so the command moved to the background as %s. %s A message arrives when it exits; task_stop stops it.", formatSeconds(c.after), info.ID, outputNote(info.LogPath))
	if c.timeout > 0 {
		left := seconds(c.timeout) - now.Sub(info.Started)
		s += fmt.Sprintf(" Its %s-second timeout still applies: it is stopped in about %ds unless it exits first.", formatSeconds(c.timeout), max(0, int(math.Ceil(left.Seconds()))))
	}
	return s
}

func result(res ExecResult, timeout float64) core.ToolResult {
	switch {
	case res.Cancelled:
		return core.ErrorResult(withStatus(res.Output, "Command aborted"))
	case res.TimedOut:
		status := fmt.Sprintf("Command timed out after %s seconds", formatSeconds(timeout))
		if res.ShellExited > 0 {
			status += fmt.Sprintf(". The shell exited with code %d after %.1f seconds, but background processes it started kept writing output until the timeout.", res.ExitCode, res.ShellExited.Seconds())
		}
		return core.ErrorResult(withStatus(res.Output, status))
	}
	text := res.Output
	if text == "" {
		text = "(no output)"
	}
	if res.ExitCode != 0 {
		r := core.ErrorResult(withStatus(text, fmt.Sprintf("Command exited with code %d", res.ExitCode)))
		r.Detail = fmt.Sprintf("Command exited with code %d", res.ExitCode)
		if last := lastLine(res.Output); last != "" {
			r.Detail += ": " + last
		}
		return r
	}
	return core.TextResult(text)
}

// ExecResult is how one command ended, with its truncated output. Err is set
// when the command could not start. ShellExited is when the shell exited,
// measured from the start, if it exited before a timeout; zero otherwise.
type ExecResult struct {
	Outcome     core.Outcome
	Output      string
	ExitCode    int
	Elapsed     time.Duration
	TimedOut    bool
	Cancelled   bool
	ShellExited time.Duration
	Err         error
	Compress    *core.Compression
}

// complete turns how a command ended and its output into the result, with
// trs's summary when a parser is given and the command was not stopped.
func complete(out *output, end core.JobEnd, p *parser) ExecResult {
	res := ExecResult{Outcome: end.Outcome, ExitCode: end.ExitCode, TimedOut: end.TimedOut, Cancelled: end.Cancelled, ShellExited: end.ShellExited, Elapsed: end.Elapsed}
	if (res.TimedOut || res.Cancelled) && p != nil {
		res.Compress = &core.Compression{Parser: p.args, Fallback: "exit", RawBytes: out.total}
		p = nil
	}
	var c *core.Compression
	res.Output, c = out.finish(res.ExitCode, p)
	if c != nil {
		res.Compress = c
	}
	return res
}

// AppliedPrefix returns the prefix Command applies, or an empty string when
// the command already starts with the prefix or a skip string.
func AppliedPrefix(command string, s core.BashSettings) string {
	p := strings.TrimRight(s.Prefix, " ")
	if p == "" || command == p || strings.HasPrefix(command, p+" ") {
		return ""
	}
	for _, skip := range s.PrefixSkip {
		if skip != "" && strings.HasPrefix(command, skip) {
			return ""
		}
	}
	return p
}

// Command applies the command prefix unless the command already starts with
// it or with a skip string. The prefix wraps the whole command as
// `<prefix> bash -c '<command>'`, so compound commands and keywords work.
func Command(command string, s core.BashSettings) string {
	p := AppliedPrefix(command, s)
	if p == "" {
		return command
	}
	return p + " bash -c " + shellQuote(command)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Environ returns the process environment followed by the supplied variables in key order.
func Environ(extra map[string]string) []string {
	env := os.Environ()
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+extra[k])
	}
	return env
}

// Exec runs command the way the bash tool does: with the bash.prefix
// setting, the bash environment, in env.Cwd, and with the output truncated
// and saved to env.Blobs. A zero timeout means none.
func Exec(ctx context.Context, env core.ToolEnv, command string, timeout time.Duration) ExecResult {
	return run(ctx, env, command, timeout, nil)
}

// run is Exec that, given a parser, may send trs's summary of the output.
func run(ctx context.Context, env core.ToolEnv, command string, timeout time.Duration, p *parser) ExecResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	if ctx.Err() != nil {
		return ExecResult{Cancelled: true}
	}
	original := command
	command = Command(command, env.Bash)
	pr, pw, err := os.Pipe()
	if err != nil {
		return ExecResult{Err: err}
	}
	cmd := exec.Command("bash", "-c", command) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	cmd.Dir = env.Cwd
	cmd.Env = Environ(env.Bash.Env)
	if exe, err := os.Executable(); err == nil {
		cmd.Env = append(cmd.Env, "AXON_BIN="+exe)
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := newOutput(env.Blobs)
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		out.finish(0, nil)
		return ExecResult{Err: err}
	}
	settle := launched(ctx, env, original)
	_ = pw.Close()
	pgid := cmd.Process.Pid
	started := time.Now()

	activity := make(chan struct{}, 1)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				_, _ = out.Write(buf[:n])
				select {
				case activity <- struct{}{}:
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()
	exitCh := make(chan *os.ProcessState, 1)
	go func() {
		_ = cmd.Wait()
		exitCh <- cmd.ProcessState
	}()

	var deadline <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		deadline = t.C
	}
	grace := time.NewTimer(exitGrace)
	grace.Stop()
	defer grace.Stop()

	var (
		state      *os.ProcessState
		exitedAt   time.Duration
		graceC     <-chan time.Time
		exited     = (<-chan *os.ProcessState)(exitCh)
		eof        = (<-chan struct{})(readDone)
		readClosed bool
		reason     string
	)
loop:
	for {
		select {
		case <-ctx.Done():
			reason = "aborted"
			break loop
		case <-deadline:
			reason = "timeout"
			break loop
		case state = <-exited:
			exited, exitedAt = nil, time.Since(started)
			if readClosed {
				break loop
			}
			grace.Reset(exitGrace)
			graceC = grace.C
		case <-eof:
			eof, readClosed = nil, true
			if state != nil {
				break loop
			}
		case <-activity:
			if state != nil {
				grace.Reset(exitGrace)
			}
		case <-graceC:
			break loop
		}
	}

	shellExitedFirst := state != nil
	if reason != "" {
		KillGroup(pgid)
		if state == nil {
			select {
			case state = <-exitCh:
			case <-time.After(2 * time.Second):
			}
		}
	}
	if reason != "" && !readClosed {
		select {
		case <-readDone:
		case <-time.After(exitGrace):
		}
	}
	_ = pr.Close()
	<-readDone
	end := core.JobEnd{ExitCode: exitCode(state), TimedOut: reason == "timeout", Cancelled: reason == "aborted", Outcome: Settle(state, reason == "timeout", reason == "aborted")}
	settle(end.Outcome)
	if end.TimedOut && shellExitedFirst {
		end.ShellExited = exitedAt
	}
	res := complete(out, end, p)
	res.Elapsed = time.Since(started)
	return res
}

func launched(ctx context.Context, env core.ToolEnv, command string) func(core.Outcome) {
	if env.Observe == nil {
		return func(core.Outcome) {}
	}
	origin := core.OriginMain
	if core.Parent(ctx) != "" {
		origin = core.OriginScript
	}
	return env.Observe.Launched(core.Launch{Command: strings.TrimSpace(command), Dir: env.Cwd, Prefix: AppliedPrefix(command, env.Bash), Origin: origin})
}

// lastLine is the last non-blank line of s, trimmed.
func lastLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

func withStatus(text, status string) string {
	if text == "" {
		return status
	}
	return text + "\n\n" + status
}

// Settle classifies a process state, giving timeout and cancellation priority.
func Settle(state *os.ProcessState, timedOut, cancelled bool) core.Outcome {
	if timedOut {
		return core.Outcome{Kind: core.OutcomeTimeout}
	}
	if cancelled {
		return core.Outcome{Kind: core.OutcomeCancelled}
	}
	if state == nil {
		return core.Outcome{Kind: core.OutcomeUnknown}
	}
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return core.Outcome{Kind: core.OutcomeSignal}
	}
	return core.Outcome{Kind: core.OutcomeExit, Code: state.ExitCode()}
}

func exitCode(state *os.ProcessState) int {
	if state == nil {
		return 1
	}
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return state.ExitCode()
}

// KillGroup stops the group before killing it: on macOS a killed child can
// wake its shell before the shell is signalled, letting `a; b` start b.
func KillGroup(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGSTOP)
	if syscall.Kill(-pgid, syscall.SIGKILL) != nil {
		_ = syscall.Kill(pgid, syscall.SIGKILL)
	}
}

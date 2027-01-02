package localtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/activity"
	"github.com/cheetahbyte/project-callosum/internal/loginshell"
)

const (
	DefaultShellTimeout = 30 * time.Second
	// MaxShellTimeout is the largest timeout_seconds a shell call may ask for,
	// long enough for a full test suite in the foreground.
	MaxShellTimeout     = 30 * time.Minute
	MaxShellResultBytes = 64 << 10

	// streamBudget is the encoded JSON size allowed for stdout and for stderr,
	// leaving room for the other fields within MaxShellResultBytes.
	streamBudget = 30 << 10
	markerBudget = 64
	// waitDelay bounds how long a reap waits for descendants that keep the
	// output pipes open.
	waitDelay = 2 * time.Second
	shellPath = "/bin/sh"
)

type ShellProtection struct {
	DataDir       string
	ControlSocket string
	PassEnv       []string
	RedactSecrets []string
}

func OpenNative(path string) (*Workspace, error) {
	return OpenRuntime(path, ShellProtection{})
}

func OpenRuntime(path string, protection ShellProtection) (*Workspace, error) {
	return openShellWorkspace(path, OpenWritable, protection)
}

// OpenConnected opens a long-lived Computer workspace with native shell
// execution. Only hold the writer slot during each operation so an idle
// pairing does not prevent other runtimes from using the same directory.
func OpenConnected(path string) (*Workspace, error) {
	return openShellWorkspace(path, OpenEditable, ShellProtection{})
}

func openShellWorkspace(path string, open func(string) (*Workspace, error), protection ShellProtection) (*Workspace, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.New("open workspace: invalid path")
	}
	launcher, args, err := protectedShell(abs, protection)
	if err != nil {
		return nil, err
	}
	w, err := open(path)
	if err != nil {
		return nil, err
	}
	w.dir, w.shellExec, w.shellArgs = abs, launcher, args
	w.shellPassEnv = slices.Clone(protection.PassEnv)
	w.shellSecrets = slices.Clone(protection.RedactSecrets)
	w.stop, w.cancel = context.WithCancel(context.Background())
	return w, nil
}

func (w *Workspace) Background(ctx context.Context, command, cwd string) (argv []string, dir string, env []string, err error) {
	if w.stop == nil {
		return nil, "", nil, errors.New("this workspace runs no commands")
	}
	if strings.TrimSpace(command) == "" || strings.IndexByte(command, 0) >= 0 {
		return nil, "", nil, errors.New("command must be non-empty text")
	}
	if cwd == "" {
		cwd = "."
	}
	if err = checkPath(&cwd); err != nil {
		return nil, "", nil, err
	}
	f, _, err := openKind(w.root, cwd, true)
	if err != nil {
		return nil, "", nil, err
	}
	closeReadOnly(f)
	argv = append([]string{w.shellExec}, append(slices.Clone(w.shellArgs), "-c", command)...)
	return argv, filepath.Join(w.dir, filepath.Clean(cwd)), loginshell.Default.AgentEnvironmentWith(ctx, w.shellPassEnv).Env, nil
}

func (w *Workspace) RedactShellOutput(ctx context.Context, s string) string {
	envRes := loginshell.Default.AgentEnvironmentWith(ctx, w.shellPassEnv)
	return loginshell.RedactValues(s, slices.Concat(w.shellSecrets, envRes.Secrets))
}

type shellResult struct {
	Status    string `json:"status"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Truncated bool   `json:"truncated"`
}

func (w *Workspace) shell(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Command        *string `json:"command"`
		Cwd            *string `json:"cwd"`
		TimeoutSeconds *int    `json:"timeout_seconds"`
	}
	usage := `{"command": string, "cwd"?: string, "timeout_seconds"?: integer}`
	if err := decode(raw, &a, usage); err != nil {
		return nil, err
	}
	if a.Command == nil || *a.Command == "" {
		return nil, argError("command is required")
	}
	if strings.IndexByte(*a.Command, 0) >= 0 {
		return nil, argError("command contains invalid characters")
	}
	timeout := DefaultShellTimeout
	if a.TimeoutSeconds != nil {
		maxSeconds := int(MaxShellTimeout / time.Second)
		// Compare before converting, so a huge value cannot overflow into range.
		if *a.TimeoutSeconds < 1 || *a.TimeoutSeconds > maxSeconds {
			return nil, argError(fmt.Sprintf("timeout_seconds must be between 1 and %d", maxSeconds))
		}
		timeout = time.Duration(*a.TimeoutSeconds) * time.Second
	}
	cwd := "."
	if a.Cwd != nil {
		cwd = *a.Cwd
		if err := checkPath(&cwd); err != nil {
			return nil, argError(strings.Replace(err.Error(), "path", "cwd", 1))
		}
	}
	f, _, err := openKind(w.root, cwd, true)
	if err != nil {
		return nil, err
	}
	closeReadOnly(f)
	dir := filepath.Join(w.dir, filepath.Clean(cwd))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(w.stop, cancel)()
	return w.locked(ctx, func() (any, error) {
		return w.runShell(ctx, *a.Command, dir, timeout), nil
	})
}

func (w *Workspace) runShell(ctx context.Context, command, dir string, timeout time.Duration) shellResult {
	envRes := loginshell.Default.AgentEnvironmentWith(ctx, w.shellPassEnv)
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var stdout, stderr capture
	args := append(slices.Clone(w.shellArgs), "-c", command)
	cmd := exec.CommandContext(tctx, w.shellExec, args...) //nolint:gosec // G204: intentional execution via the trusted workspace launcher
	cmd.Dir = dir
	cmd.Env = envRes.Env
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if live := activity.OutputOf(ctx); live != nil {
		cmd.Stdout, cmd.Stderr = io.MultiWriter(&stdout, live.Stdout()), io.MultiWriter(&stderr, live.Stderr())
	}
	cmd.WaitDelay = waitDelay

	res := shellResult{Status: "launch_failed"}
	g, err := StartGroup(ctx)
	if err == nil {
		defer g.Kill()
		g.Join(cmd)
		err = cmd.Start()
	}
	if err == nil {
		// The outcome comes from the contexts and ProcessState; Wait's error
		// only restates a non-zero exit, a signal or the WaitDelay cutoff.
		_ = cmd.Wait()
		switch {
		case ctx.Err() != nil:
			res.Status = "cancelled"
		case tctx.Err() != nil:
			res.Status = "timeout"
		default:
			code := ExitCode(cmd.ProcessState)
			res.Status, res.ExitCode = "exited", &code
		}
	}
	var cut1, cut2 bool
	res.Stdout, cut1 = stdout.text()
	res.Stderr, cut2 = stderr.text()
	secrets := slices.Concat(w.shellSecrets, envRes.Secrets)
	res.Stdout = loginshell.RedactValues(res.Stdout, secrets)
	res.Stderr = loginshell.RedactValues(res.Stderr, secrets)
	res.Truncated = cut1 || cut2
	return res
}

// capture keeps the first streamBudget bytes written to it and at least the
// last streamBudget of the rest, in at most 3*streamBudget bytes, so a chatty
// command never blocks on a full pipe and memory stays bounded.
type capture struct {
	head  []byte
	tail  []byte
	total int64
}

func (c *capture) Write(p []byte) (int, error) {
	written := len(p)
	c.total += int64(written)
	n := min(len(p), streamBudget-len(c.head))
	c.head = append(c.head, p[:n]...)
	p = p[n:]
	if len(p) > streamBudget {
		p = p[len(p)-streamBudget:]
	}
	if len(c.tail)+len(p) > 2*streamBudget {
		keep := min(len(c.tail), streamBudget-len(p))
		c.tail = append(c.tail[:0], c.tail[len(c.tail)-keep:]...)
	}
	c.tail = append(c.tail, p...)
	return written, nil
}

func (c *capture) text() (string, bool) {
	headSrc, tailSrc := c.head, c.tail
	if c.total == int64(len(c.head)+len(c.tail)) {
		all := slices.Concat(c.head, c.tail)
		s := strings.ToValidUTF8(string(all), string(utf8.RuneError))
		if encodedSize(s) <= streamBudget {
			return s, false
		}
		headSrc, tailSrc = all, all
	} else if len(tailSrc) > streamBudget {
		tailSrc = tailSrc[len(tailSrc)-streamBudget:]
	}
	// Each part consumes at most half raw bytes, because no rune encodes
	// shorter than it is, so the parts never overlap or reach a buffer edge
	// that is not also an edge of the stream.
	half := (streamBudget - markerBudget) / 2
	h := headLen(headSrc, half)
	t := tailLen(tailSrc, half)
	marker := fmt.Sprintf("\n[... %d bytes omitted ...]\n", c.total-int64(h+t))
	valid := func(b []byte) string { return strings.ToValidUTF8(string(b), string(utf8.RuneError)) }
	return valid(headSrc[:h]) + marker + valid(tailSrc[len(tailSrc)-t:]), true
}

func headLen(b []byte, budget int) int {
	i, size := 0, 0
	for i < len(b) && utf8.FullRune(b[i:]) {
		r, n := utf8.DecodeRune(b[i:])
		if size += encodedLen(r); size > budget {
			break
		}
		i += n
	}
	return i
}

func tailLen(b []byte, budget int) int {
	j, size := len(b), 0
	for j > 0 {
		r, n := utf8.DecodeLastRune(b[:j])
		if size += encodedLen(r); size > budget {
			break
		}
		j -= n
	}
	for j < len(b) && !utf8.RuneStart(b[j]) {
		j++
	}
	return len(b) - j
}

func encodedSize(s string) int {
	size := 0
	for _, r := range s {
		size += encodedLen(r)
	}
	return size
}

func encodedLen(r rune) int {
	switch {
	case r == '"', r == '\\', r == '\b', r == '\f', r == '\n', r == '\r', r == '\t':
		return 2
	case r < 0x20, r == '<', r == '>', r == '&', r == '\u2028', r == '\u2029':
		return 6
	default:
		return utf8.RuneLen(r)
	}
}

package localtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultShellTimeout applies when a shell call gives no timeout_seconds.
	DefaultShellTimeout = 30 * time.Second
	// MaxShellTimeout is the largest timeout_seconds a shell call may ask for.
	MaxShellTimeout = 120 * time.Second
	// MaxShellResultBytes bounds the whole JSON result of a shell call.
	MaxShellResultBytes = 64 << 10

	// streamBudget is the encoded JSON size allowed for stdout and for stderr,
	// leaving room for the other fields within MaxShellResultBytes.
	streamBudget = 30 << 10
	// waitDelay bounds how long a reap waits for descendants that keep the
	// output pipes open.
	waitDelay = 2 * time.Second
	shellPath = "/bin/sh"
	shellPATH = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"
)

// shellEnvKeys are the only host variables a command inherits; none of them
// is expected to hold a secret.
var shellEnvKeys = []string{"HOME", "USER", "LOGNAME", "TMPDIR", "LANG"}

// OpenNative opens the directory at path like OpenWritable and also offers
// shell: unrestricted native execution as the OS user. This is not a sandbox;
// commands can reach anything the user can, regardless of the Workspace.
func OpenNative(path string) (*Workspace, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.New("open workspace: invalid path")
	}
	w, err := OpenWritable(path)
	if err != nil {
		return nil, err
	}
	w.dir = abs
	w.stop, w.cancel = context.WithCancel(context.Background())
	return w, nil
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
		timeout = time.Duration(*a.TimeoutSeconds) * time.Second
		if *a.TimeoutSeconds < 1 || timeout > MaxShellTimeout {
			return nil, argError(fmt.Sprintf("timeout_seconds must be between 1 and %d", int(MaxShellTimeout/time.Second)))
		}
	}
	cwd := "."
	if a.Cwd != nil {
		cwd = *a.Cwd
		if err := checkPath(&cwd); err != nil {
			return nil, argError(strings.Replace(err.Error(), "path", "cwd", 1))
		}
	}
	// Containment of cwd is a convenience check, not isolation: the command
	// itself can go anywhere.
	f, _, err := openKind(w.root, cwd, true)
	if err != nil {
		return nil, err
	}
	closeReadOnly(f)
	dir := filepath.Join(w.dir, filepath.Clean(cwd))

	// Close cancels running commands, then waits for them to be reaped.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(w.stop, cancel)()
	return w.locked(ctx, func() (any, error) {
		return runShell(ctx, *a.Command, dir, timeout), nil
	})
}

// runShell runs command in its own process group and reaps it. The group is
// killed on timeout or cancellation, after the shell exits, and when this
// process dies, so that no command outlives its settlement or its owner;
// descendants that left the group may survive.
func runShell(ctx context.Context, command, dir string, timeout time.Duration) shellResult {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var stdout, stderr capture
	// Running the model's command is the purpose of the native shell grant.
	cmd := exec.CommandContext(tctx, shellPath, "-c", command) //nolint:gosec // G204: intentional unrestricted execution, see OpenNative
	cmd.Dir = dir
	cmd.Env = shellEnv()
	cmd.Stdout, cmd.Stderr = &stdout, &stderr // stdin is /dev/null
	cmd.WaitDelay = waitDelay

	res := shellResult{Status: "launch_failed"}
	g, err := startGroup(ctx)
	if err == nil {
		defer g.kill() // also once the shell exits, before the result returns
		g.join(cmd)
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
			code := exitCode(cmd.ProcessState)
			res.Status, res.ExitCode = "exited", &code
		}
	}
	var cut1, cut2 bool
	res.Stdout, cut1 = stdout.text()
	res.Stderr, cut2 = stderr.text()
	res.Truncated = cut1 || cut2
	return res
}

func shellEnv() []string {
	env := []string{"PATH=" + shellPATH, "TERM=dumb"}
	for _, k := range shellEnvKeys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// capture keeps the first streamBudget bytes written to it and discards the
// rest, so a chatty command never blocks on a full pipe.
type capture struct {
	buf  []byte
	over bool
}

func (c *capture) Write(p []byte) (int, error) {
	n := min(len(p), streamBudget-len(c.buf))
	c.buf = append(c.buf, p[:n]...)
	c.over = c.over || n < len(p)
	return len(p), nil
}

// text returns the captured bytes as valid UTF-8 whose JSON encoding fits in
// streamBudget, and whether anything was dropped.
func (c *capture) text() (string, bool) {
	b := c.buf
	if c.over {
		b = trimPartialRune(b)
	}
	s := strings.ToValidUTF8(string(b), string(utf8.RuneError))
	size := 0
	for i, r := range s {
		size += encodedLen(r)
		if size > streamBudget {
			return s[:i], true
		}
	}
	return s, c.over
}

// encodedLen is an upper bound on the JSON-encoded size of r.
func encodedLen(r rune) int {
	switch {
	case r == '"' || r == '\\':
		return 2
	case r < 0x20, r == '<', r == '>', r == '&', r == '\u2028', r == '\u2029':
		return 6
	default:
		return utf8.RuneLen(r)
	}
}

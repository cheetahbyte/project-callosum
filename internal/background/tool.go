//go:build darwin || linux

package background

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// maxDiagnostic bounds the stderr of a failed command kept in its error.
const maxDiagnostic = 2000

// tool is the command of a service manager.
type tool struct {
	path string
	env  []string // all of its environment
}

// run returns the command's stdout. Cancelling stops the command, not
// necessarily what the service manager already began.
func (t tool) run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, t.path, args...) //nolint:gosec // The system's service manager with arguments of this package.
	cmd.Dir, cmd.Env, cmd.WaitDelay = "/", t.env, time.Second
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return "", fmt.Errorf("interrupted during %s; check the status: %w", filepath.Base(t.path), ctx.Err())
	case err != nil:
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(t.path), err, printable(diag.Bytes()))
	}
	return out.String(), nil
}

// exitCode returns the exit code in err, or -1.
func exitCode(err error) int {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode()
	}
	return -1
}

// printable makes a command's diagnostics safe to show on a terminal.
func printable(diag []byte) string {
	text := strings.ToValidUTF8(string(diag[:min(len(diag), maxDiagnostic)]), "?")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text))
}

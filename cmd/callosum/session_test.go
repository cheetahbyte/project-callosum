package main

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// runPiped runs the built callosum command in dir with only env set,
// stdin as input and stdout and stderr captured through pipes.
func runPiped(t *testing.T, dir string, env []string, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), sessionBinary(t), args...) //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin = strings.NewReader(stdin)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), diag.String(), code
}

func TestNoArgumentsPipedPrintsUsage(t *testing.T) {
	out, diag, code := runPiped(t, t.TempDir(), []string{}, "")
	if code != 0 || !strings.HasPrefix(out, "Usage: callosum") || diag != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestToolOrLimitFlagWithoutPromptPipedIsUsageError(t *testing.T) {
	for _, args := range [][]string{{"--read-only"}, {"--max-requests", "4"}, {"--timeout", "1m"}} {
		out, diag, code := runPiped(t, t.TempDir(), []string{}, "", args...)
		if code != 2 || out != "" || !strings.HasPrefix(diag, "Usage: callosum") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, diag)
		}
	}
}

func TestInteractiveFlagsRemoved(t *testing.T) {
	for _, args := range [][]string{{"--interactive"}, {"--resume", "unused"}} {
		out, diag, code := runPiped(t, t.TempDir(), nil, "never sent", args...)
		if code != 2 || out != "" || !strings.HasPrefix(diag, "Usage: callosum") {
			t.Fatalf("args %v: exit %d, out %q, err %q", args, code, out, diag)
		}
	}
}

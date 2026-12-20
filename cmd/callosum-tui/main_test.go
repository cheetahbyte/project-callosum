package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runPiped runs callosum-tui in dir with only env set and stdin as input.
func runPiped(t *testing.T, bin, dir string, env []string, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, args...) //nolint:gosec // Runs the binary this package built.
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

func TestHelpNeedsNothing(t *testing.T) {
	out, diag, code := runPiped(t, tuiBin, t.TempDir(), []string{}, "", "--help")
	if code != 0 || !strings.Contains(out, "Usage: callosum-tui") || diag != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"--read-only", "--allow-write"}, {"--allow-native", "--read-only"}, {"prompt"}, {"--bogus"}} {
		out, diag, code := runPiped(t, tuiBin, t.TempDir(), []string{}, "", args...)
		if code != 2 || out != "" || !strings.Contains(diag, "Usage:") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, diag)
		}
	}
}

func TestMissingCallosum(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "callosum")
	_, diag, code := runPiped(t, tuiBin, t.TempDir(), []string{}, "", "--callosum", missing)
	if code != 1 || !strings.Contains(diag, missing) {
		t.Fatalf("exit %d, stderr %q", code, diag)
	}
	_, diag, code = runPiped(t, tuiBin, t.TempDir(), []string{"CALLOSUM_BIN=" + missing}, "")
	if code != 1 || !strings.Contains(diag, missing) {
		t.Fatalf("CALLOSUM_BIN: exit %d, stderr %q", code, diag)
	}
	// Alone in a directory and with no PATH, there is nothing to find.
	alone := filepath.Join(t.TempDir(), "callosum-tui")
	data, err := os.ReadFile(tuiBin) //nolint:gosec // The binary this package built.
	if err == nil {
		err = os.WriteFile(alone, data, 0o700) //nolint:gosec // The copy must be executable.
	}
	if err != nil {
		t.Fatal(err)
	}
	_, diag, code = runPiped(t, alone, t.TempDir(), []string{}, "")
	if code != 1 || !strings.Contains(diag, "cannot find the callosum binary") {
		t.Fatalf("lookup: exit %d, stderr %q", code, diag)
	}
}

func TestPipedSession(t *testing.T) {
	p := newProvider(t, func(n int, s *stream) { s.answer([]string{"one", "two"}[n]) })
	out, diag, code := runPiped(t, tuiBin, t.TempDir(), p.env(t), "first\nsecond\n", "--read-only")
	if code != 0 || out != "one\ntwo\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
	if got := p.latest(); !slices.Equal(got, []string{"first", "one", "second"}) {
		t.Fatalf("second turn sent as %q", got)
	}
	if strings.ContainsRune(out+diag, 0x1b) {
		t.Fatalf("control sequences in piped output:\nstdout %q\nstderr %q", out, diag)
	}
	if !strings.Contains(diag, "read-only") || strings.Count(diag, "completed · ") != 2 {
		t.Fatalf("stderr %q", diag)
	}
}

func TestFailedRunKeepsPartialTextAndQuitExitsZero(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.text("partial") }) // ends without settling
	out, diag, code := runPiped(t, tuiBin, t.TempDir(), p.env(t), "fail\n")
	if code != 0 || out != "partial\n" || !strings.Contains(diag, "callosum: ") || !strings.Contains(diag, "failed · ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestAllowNativeWarnsAtStart(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.answer("unused") })
	_, diag, code := runPiped(t, tuiBin, t.TempDir(), p.env(t), "", "--allow-native")
	if code != 0 || !strings.Contains(diag, "warning: every run may execute any shell command") {
		t.Fatalf("exit %d, stderr %q", code, diag)
	}
}

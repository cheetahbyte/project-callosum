package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
)

func TestHostedRestartUsesExactSessionIDEvenBeforeFirstSave(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	a := attachUI{state: terminalapi.StateResult{SessionID: "fresh-session"}}
	if !a.runCommand("restart", "") || !a.quitting || a.restartHosted == nil {
		t.Fatal("/restart did not request client replacement")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := a.restartHosted.argv, []string{exe, "--resume", "fresh-session"}; !slices.Equal(got, want) {
		t.Fatalf("restart command = %q, want %q", got, want)
	}
}

func TestHostedRestartRejectsUnavailableBinaryBeforeDetaching(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	if plan, err := prepareHostedRestart(filepath.Join(root, "missing-axon"), "session-id"); plan != nil || err == nil {
		t.Fatalf("missing executable: plan = %v, error = %v", plan, err)
	}
}

func TestRestartKeepsTheSelectedModelAndEffort(t *testing.T) {
	a := attachUI{state: terminalapi.StateResult{SessionID: "conv", Model: "demo/team/m", Thinking: "high"}}
	if !a.runCommand("restart", "") || a.restartHosted == nil {
		t.Fatal("/restart did not request client replacement")
	}
	got, err := parseLaunch(a.restartHosted.argv[1:], io.Discard)
	if want := (launch{resume: "conv", model: "demo/team/m", effort: "high"}); err != nil || got != want {
		t.Fatalf("restart launches %+v, %v; want %+v", got, err, want)
	}
}

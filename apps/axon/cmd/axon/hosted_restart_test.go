package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedRestartUsesExactSessionIDEvenBeforeFirstSave(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	a := attachUI{localHost: true, state: terminalapi.StateResult{SessionID: "fresh-session"}}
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

func TestHostedRestartKeepsRunningTerminalAttached(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	a := attachUI{localHost: true, screen: tui.NewScreen(nil), width: 80, running: true}
	if !a.runCommand("restart", "") {
		t.Fatal("/restart was not handled locally")
	}
	if a.quitting || a.restartHosted != nil {
		t.Fatal("/restart would leave the terminal during an active run")
	}
}

func TestHostedRestartRejectsUnavailableBinaryBeforeDetaching(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	if plan, err := prepareHostedRestart(filepath.Join(root, "missing-axon"), "session-id", false); plan != nil || err == nil {
		t.Fatalf("missing executable: plan = %v, error = %v", plan, err)
	}
}

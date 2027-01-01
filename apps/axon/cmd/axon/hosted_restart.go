package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) hostedRestart() {
	if a.sending || a.running && a.state.SessionID == "" {
		a.notice(tui.StyleDim, "The run is still starting. Try /restart again once it has.")
		return
	}
	if !a.confirmUnsent() {
		return
	}
	exe, err := os.Executable()
	if err == nil {
		a.restartHosted, err = prepareHostedRestart(exe, a.state.SessionID)
	}
	if err == nil {
		a.restartHosted.argv = append(a.restartHosted.argv, a.selectionFlags()...)
		a.restartHosted.dir = a.state.Cwd
	}
	if err != nil {
		a.notice(tui.StyleError, "Cannot restart: "+err.Error())
		return
	}
	a.quitting = true
}

func (a *attachUI) selectionFlags() []string {
	var flags []string
	if strings.Contains(a.state.Model, "/") {
		flags = append(flags, "--model", a.state.Model)
	}
	if slices.Contains(config.ThinkingLevels, a.state.Thinking) {
		flags = append(flags, "--effort", a.state.Thinking)
	}
	if a.state.ReadOnly {
		flags = append(flags, "--read-only")
	}
	return flags
}

type hostedRestartPlan struct {
	argv []string
	dir  string
}

func prepareHostedRestart(exe, sessionID string) (*hostedRestartPlan, error) {
	if exe == "" {
		return nil, errors.New("the Axon executable is unknown")
	}
	// Verify the installed path before detaching, not a path chosen from PATH.
	if _, err := exec.LookPath(exe); err != nil {
		return nil, err
	}
	argv := []string{exe}
	if sessionID != "" {
		argv = append(argv, "--resume", sessionID)
	}
	return &hostedRestartPlan{argv: argv}, nil
}

// exec runs after the old terminal is restored and only its client detached.
func (p *hostedRestartPlan) exec() int {
	if p.dir != "" {
		if err := os.Chdir(p.dir); err != nil {
			fmt.Fprintln(os.Stderr, "axon: restart:", err)
			return 1
		}
	}
	err := syscall.Exec(p.argv[0], p.argv, withResumeToken(os.Environ(), resumeToken)) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	fmt.Fprintln(os.Stderr, "axon: restart:", err)
	return 1
}

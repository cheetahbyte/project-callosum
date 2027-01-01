package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/cheetahbyte/axon/internal/tui"
)

// A hosted restart replaces only the terminal process. Shutdown is not a
// safe alternative: it closes the hub for every client, and a client-side
// check for peers or active work can race with a join or a new operation.
func (a *attachUI) hostedRestart() {
	if a.compacting {
		a.notice(tui.StyleDim, "Wait for the current run to finish before /restart.")
		return
	}
	if a.refuseBusy("/restart") {
		return
	}
	// The new process resumes the session only after this one stopped
	// serving it, which its other clients would hold up.
	if n := a.ownedPeers(); n != 0 {
		a.notice(tui.StyleDim, fmt.Sprintf("Wait for the %s to leave before /restart.", plural(n, "other client", "other clients")))
		return
	}
	exe, err := os.Executable()
	if err == nil {
		// A session hosted in this process ends with it and is resumed.
		if a.inProcess() {
			argv := []string{exe}
			if a.target.direct {
				argv = append(argv, "--direct")
			}
			if id := a.savedID(); id != "" {
				argv = append(argv, "--resume", id)
			}
			a.restartHosted = &hostedRestartPlan{argv: argv}
		} else {
			a.restartHosted, err = prepareHostedRestart(exe, a.state.SessionID, a.target.separate)
		}
	}
	if err != nil {
		a.notice(tui.StyleError, "Cannot restart: "+err.Error())
		return
	}
	a.quitting = true
}

type hostedRestartPlan struct {
	argv []string
}

func prepareHostedRestart(exe, sessionID string, separate bool) (*hostedRestartPlan, error) {
	if sessionID == "" {
		return nil, errors.New("no hosted session to resume")
	}
	// Verify the installed path before detaching, not a path chosen from PATH.
	if _, err := exec.LookPath(exe); err != nil {
		return nil, err
	}
	// A session may not have a log yet. --resume can locate the live host by
	// ID even then, without silently starting a different session.
	argv := []string{exe, "--resume", sessionID}
	if separate {
		// Keep later sessions of the new terminal in separate hosts too.
		argv = append(argv, "--separate-host")
	}
	return &hostedRestartPlan{argv: argv}, nil
}

// exec runs after the old terminal is restored and only its client detached.
func (p *hostedRestartPlan) exec() int {
	// Use the path, not an open descriptor to the currently running image,
	// so an executable installed by axon update is picked up.
	err := syscall.Exec(p.argv[0], p.argv, withResumeToken(os.Environ(), resumeToken)) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	fmt.Fprintln(os.Stderr, "axon: restart:", err)
	return 1
}

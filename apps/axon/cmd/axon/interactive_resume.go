package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/tui"
)

// resumeTokenEnv names the variable in which the terminal gives axon the
// token of the Program Resume Protocol (OSC 7577).
const resumeTokenEnv = "OSC7577_TOKEN" // #nosec G101 -- environment variable name, not a credential

// resumeToken is the valid token axon started with, or empty. It lives only
// here: main removes it from the environment before anything runs, so that
// no child process, such as a bash command, a hook, an MCP server, or
// an editor, can read it and forge reports. Only /restart passes it on,
// to the axon that replaces this process.
var resumeToken string

// takeResumeToken removes the token from the environment and returns it
// when valid.
func takeResumeToken() string {
	token, ok := os.LookupEnv(resumeTokenEnv)
	if !ok {
		return ""
	}
	_ = os.Unsetenv(resumeTokenEnv)
	if !tui.ValidResumeToken(token) {
		return ""
	}
	return token
}

// withResumeToken is env with the token added back, for the axon that
// /restart executes.
func withResumeToken(env []string, token string) []string {
	if token == "" {
		return env
	}
	return append(env, resumeTokenEnv+"="+token)
}

func resumeArgv(exe, root, data, id string) []string {
	if exe == "" || root == "" || strings.Contains(exe, "=") {
		return nil
	}
	argv := []string{"env", "AXON_HOME=" + root}
	if data != "" {
		argv = append(argv, "CALLOSUM_HOME="+data)
	}
	argv = append(argv, exe)
	if id != "" {
		argv = append(argv, "--resume", id)
	}
	return argv
}

func (a *attachUI) reportResume(force bool) {
	if resumeToken == "" {
		return
	}
	exe, _ := os.Executable()
	root, _ := filepath.Abs(config.Root())
	data := os.Getenv("CALLOSUM_HOME")
	if data != "" {
		data, _ = filepath.Abs(data)
	}
	a.term.ReportResume(resumeArgv(exe, root, data, a.state.SessionID), a.sessionDir(), force)
}

func (a *attachUI) quitClearsResume() bool {
	return a.userQuit && !a.signalQuit && a.restartHosted == nil
}

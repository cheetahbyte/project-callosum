// Package computercli pairs outbound Computers and selects one of
// their exposed Workspaces for a foreground Callosum agent run.
package computercli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

const usage = `Usage:
  callosum computer setup            (guided: paste invitations, then confirm)
  callosum computer setup --stdin    (invitations on stdin, one per line; access already confirmed)
  callosum computer hub install --state DIR --listen IP:PORT
  callosum computer install --state DIR [--state DIR ...] --workspace NAME=PATH [--workspace NAME=PATH ...]
  callosum computer [hub] status|start|stop|restart|uninstall
  callosum computer hub serve --state DIR --listen HOST:PORT
  callosum computer hub pair --state DIR --name NAME [--addr HOST:PORT] [--ttl 10m]
  callosum computer hub computers --state DIR
  callosum computer hub revoke --state DIR --computer ID
  callosum computer pair --state DIR              (token on stdin)
  callosum computer connect --state DIR [--state DIR ...] --workspace NAME=PATH [--workspace NAME=PATH ...]
  callosum computer hub send --state DIR --computer ID --workspace NAME --source PATH --destination RELATIVE_PATH
  callosum computer serve --state DIR --workspace NAME=PATH [--workspace NAME=PATH ...]
  callosum computer hub run --state DIR --computer ID --computer-workspace NAME
                               [--cwd DIR] [--data DIR] [--timeout 5m] [--retain] PROMPT

Setup gives each invited runtime native access as your OS user, installs one
connector for all of them and keeps runtimes and workspaces it already has.
The default workspace is work=~/Work. If setup fails, repeat it with the same
invitations.

Install starts a user service at login: hub for the Computer hub,
computer for the connector. Stop the foreground command first. Uninstall
keeps pairing keys. Status reports the service, not network connectivity.

Use distinct, owner-only state directories. Only 'computer hub serve --listen'
opens a TCP listener. The Computer dials out. 'computer connect' trusts
all named pairings with shell access as the OS user (not sandboxed), file
transfer, and desktop control when cua-driver is installed. 'computer serve'
retains its legacy list/read/edit behavior. The foreground run uses
normal local agent tools as your OS user, plus the selected Computer tools.`

// Run handles arguments following `callosum computer`.
func Run(args []string, in io.Reader, out, diag io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "hub":
			args = append([]string{"runtime"}, args[1:]...)
		case "setup", "help", "-h", "--help":
		default:
			args = append([]string{"computer"}, args...)
		}
	}
	return Legacy(args, in, out, diag)
}

// Legacy accepts argv from installed callosum-computer services.
func Legacy(args []string, in io.Reader, out, diag io.Writer) int {
	if len(args) == 2 && (args[0] == "runtime" || args[0] == "computer") && (args[1] == "--help" || args[1] == "-h" || args[1] == "help") {
		args = args[1:]
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, args, in, out, diag)
}

type command struct {
	ctx       context.Context
	in        io.Reader
	out, diag io.Writer
}

type action func(command, []string) error

var actions = map[string]action{
	"runtime serve":     runtimeServe,
	"runtime pair":      runtimePair,
	"runtime computers": runtimeComputers,
	"runtime revoke":    runtimeRevoke,
	"computer pair":     computerPair,
	"computer serve":    computerServe,
	"computer connect":  computerConnect,
	"runtime send":      runtimeSend,
	"runtime run":       runtimeRun,
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	}
	c := command{ctx: ctx, in: stdin, out: stdout, diag: stderr}
	do, rest := find(args)
	if do == nil {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	err := do(c, rest)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	}
	_, _ = fmt.Fprintln(stderr, "callosum computer:", err)
	if errors.Is(err, control.ErrUnavailable) {
		_, _ = fmt.Fprintln(stderr, "Start 'callosum computer hub serve' first.")
	}
	if errors.Is(err, errUsage) {
		return 2
	}
	return 1
}

// find returns the action of one or two words that args start with.
func find(args []string) (action, []string) {
	for words := range min(len(args), 2) {
		if do := actions[strings.Join(args[:words+1], " ")]; do != nil {
			return do, args[words+1:]
		}
	}
	return nil, nil
}

var errUsage = errors.New("invalid arguments")

func flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parse(fs *flag.FlagSet, args []string, positional int, required string, values ...*string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		// Flag errors can quote arbitrary arguments, including a misplaced token.
		return fmt.Errorf("%w: see callosum-computer --help", errUsage)
	}
	if fs.NArg() != positional {
		return fmt.Errorf("%w: expected %d positional arguments", errUsage, positional)
	}
	for _, value := range values {
		if strings.TrimSpace(*value) == "" {
			return fmt.Errorf("%w: %s required", errUsage, required)
		}
	}
	return nil
}

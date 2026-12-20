// Command callosum-tui is an interactive terminal for Callosum. It runs
// the callosum command for every turn.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

const usage = `Usage: callosum-tui [--read-only | --allow-write | --allow-native]
                    [--resume ID] [--callosum PATH]

An interactive conversation with Callosum in this workspace. Each line is
a prompt; the first starts a conversation and later ones continue it.
A tool flag grants that access to every run of the session. --resume
shows a saved conversation and continues it. Type /help for commands.
Ctrl-C interrupts a run; Ctrl-D or /quit exits.

Every turn runs the callosum command, found by --callosum, CALLOSUM_BIN,
next to this program, or on PATH, with this environment: set SOMA_URL,
SOMA_TOKEN, SOMA_UPSTREAM and SOMA_MODEL as for callosum.`

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, in, out, errOut *os.File) int {
	flags := flag.NewFlagSet("callosum-tui", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	readOnly := flags.Bool("read-only", false, "")
	allowWrite := flags.Bool("allow-write", false, "")
	native := flags.Bool("allow-native", false, "")
	resume := flags.String("resume", "", "")
	binary := flags.String("callosum", "", "")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(out, usage)
		return 0
	}
	grants := 0
	access := terminal.AccessNone
	for _, g := range []struct {
		set bool
		a   terminal.Access
	}{{*readOnly, terminal.AccessReadOnly}, {*allowWrite, terminal.AccessWrite}, {*native, terminal.AccessNative}} {
		if g.set {
			grants++
			access = g.a
		}
	}
	if err != nil || flags.NArg() > 0 || grants > 1 {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	path, err := lookup(*binary)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum-tui:", err)
		return 1
	}
	workspace, err := os.Getwd()
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum-tui: cannot resolve workspace")
		return 1
	}

	input := terminal.OpenTerminal(int(in.Fd()))
	defer input.Restore()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	interrupts := make(chan struct{}, 1)
	var ended atomic.Int64 // the terminating signal's number
	go func() {
		for sig := range signals {
			if sig == os.Interrupt {
				select {
				case interrupts <- struct{}{}:
				default:
				}
				continue
			}
			if s, ok := sig.(syscall.Signal); ok {
				ended.Store(int64(s))
			}
			stop()
		}
	}()

	session := &terminal.Session{
		Transport:  &terminal.CLI{Path: path},
		In:         in,
		Out:        out,
		Err:        errOut,
		Interrupts: interrupts,
		Access:     access,
		Workspace:  workspace,
		Resume:     *resume,
		Input:      input,
		Styled:     terminal.IsTerminal(int(errOut.Fd())),
		Color:      os.Getenv("NO_COLOR") == "",
	}
	err = session.Run(ctx)
	switch {
	case ended.Load() != 0:
		return 128 + int(ended.Load())
	case err != nil:
		_, _ = fmt.Fprintln(errOut, "callosum-tui:", err)
		return 1
	}
	return 0
}

// lookup finds the callosum binary.
func lookup(flagPath string) (string, error) {
	explicit := flagPath
	if explicit == "" {
		explicit = os.Getenv("CALLOSUM_BIN")
	}
	if explicit != "" {
		path, err := exec.LookPath(explicit)
		if err != nil {
			return "", fmt.Errorf("callosum binary %q is not an executable file", explicit)
		}
		return path, nil
	}
	if self, err := os.Executable(); err == nil {
		if path, err := exec.LookPath(filepath.Join(filepath.Dir(self), "callosum")); err == nil {
			return path, nil
		}
	}
	path, err := exec.LookPath("callosum")
	if err != nil {
		return "", errors.New("cannot find the callosum binary: pass --callosum PATH, set CALLOSUM_BIN, or install callosum next to callosum-tui or on PATH")
	}
	return path, nil
}

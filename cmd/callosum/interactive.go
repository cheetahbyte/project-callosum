package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// start runs the interactive session for a command line with no positional
// arguments and either --interactive or stdin and stdout on a terminal, and
// run for everything else.
func start(args []string, in, out, errOut *os.File) int {
	flags := flag.NewFlagSet("callosum", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	interactive := flags.Bool("interactive", false, "")
	mcpFile := flags.String("mcp-server", "", "")
	resume := flags.String("resume", "", "")
	// No tool flag: the session sets no permissions of its own. A tool flag
	// leaves the command line to run, which reports it as a usage error.
	timeout := flags.Duration("timeout", 0, "")
	maxRequests := flags.Int("max-requests", 0, "")
	maxCalls := flags.Int("max-calls", 0, "")
	upstream := flags.String("upstream", "", "")
	model := flags.String("model", "", "")
	effort := flags.String("effort", "", "")
	// Any other flag, or a positional argument, leaves the command line to
	// run: it prints help, runs the command, or reports a usage error, also
	// for --interactive or --resume, which it does not take.
	err := flags.Parse(args)
	terminals := terminal.IsTerminal(int(in.Fd())) && terminal.IsTerminal(int(out.Fd()))
	if err != nil || flags.NArg() > 0 || !*interactive && !terminals {
		return run(args, safeOutput(out), safeOutput(errOut))
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	// Limits are checked here, before the session starts, with the bounds
	// the runtime applies to every turn; an unset flag leaves its default.
	budget := terminal.Budget{Timeout: *timeout, MaxRequests: *maxRequests, MaxCalls: *maxCalls}
	badLimit := set["timeout"] && *timeout <= 0 ||
		set["max-requests"] && (*maxRequests < 1 || *maxRequests > runtime.MaxRequests) ||
		set["max-calls"] && (*maxCalls < 1 || *maxCalls > runtime.MaxCalls)
	chosen := terminal.Choice{Upstream: *upstream, Model: *model, Effort: *effort}
	blank := set["resume"] && strings.TrimSpace(*resume) == "" || set["model"] && strings.TrimSpace(*model) == "" || set["effort"] && strings.TrimSpace(*effort) == "" ||
		set["upstream"] && strings.TrimSpace(*upstream) == "" || set["mcp-server"] && strings.TrimSpace(*mcpFile) == ""
	if badLimit || blank {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	var path string
	if *mcpFile != "" {
		path, err = filepath.Abs(*mcpFile)
		if err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: cannot resolve the MCP definition path; nothing was started or sent")
			return 2
		}
	}
	return session(budget, chosen, *resume, path, in, out, errOut)
}

// safeOutput is f as the command writes to it: text written to a terminal
// cannot control it, while a pipe or a file gets the text unchanged.
func safeOutput(f *os.File) io.Writer {
	if terminal.IsTerminal(int(f.Fd())) {
		return terminal.VisibleWriter(f)
	}
	return f
}

// session runs the interactive session. Its turns, inspections and
// steering are performed by the runtime in this process.
func session(budget terminal.Budget, chosen terminal.Choice, resume, mcpFile string, in, out, errOut *os.File) int {
	workspace, err := os.Getwd()
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: cannot resolve workspace")
		return 1
	}
	// A missing or refused setting is reported by the turn that needs it:
	// inspection and steering contact no model.
	transport := &inProcess{dataDir: dataDir(), home: userHome(), env: environment, mcpFile: mcpFile}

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

	styled := terminal.IsTerminal(int(errOut.Fd()))
	s := &terminal.Session{
		Transport:  transport,
		Jobs:       transport.Jobs,
		In:         in,
		Out:        out,
		Err:        errOut,
		Interrupts: interrupts,
		Budget:     budget,
		Choice:     chosen,
		Workspace:  workspace,
		Resume:     resume,
		Input:      input,
		Styled:     styled,
		Color:      os.Getenv("NO_COLOR") == "",
		// The session edits input itself when it can draw on a terminal;
		// otherwise it reads plain lines between runs.
		Editor:      input != nil && styled,
		OutTerminal: terminal.IsTerminal(int(out.Fd())),
		Width:       func() int { return terminal.Width(int(errOut.Fd())) },
	}
	err = s.Run(ctx)
	switch {
	case ended.Load() != 0:
		return 128 + int(ended.Load())
	case err != nil:
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	return 0
}

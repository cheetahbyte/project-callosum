package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func init() {
	commands[""] = interactiveCommand
}

// launch is how `axon` without a subcommand runs: a terminal by default,
// or with --headless a host on a Unix socket, or on standard streams.
type launch struct {
	callosum                          bool
	resume                            string // an id, a log path, or last
	direct, separate, headless, stdio bool
	model, effort                     string
	readOnly                          *bool
	grace                             time.Duration
}

const launchUsage = `usage: axon [-c | --resume <id>] [--direct | --separate-host]
       axon --callosum [-c | --resume <id>] [--model <provider/model>] [--effort <level>]
       axon --headless [--stdio] [-c | --resume <id>] [--model <provider/model>] [--effort <level>] [--ro] [--grace <duration>]
       axon <command> [arguments]`

func parseLaunch(args []string, output io.Writer) (launch, error) {
	fs := flag.NewFlagSet("axon", flag.ContinueOnError)
	fs.SetOutput(output)
	callosum := fs.Bool("callosum", false, "use the experimental Callosum backend")
	cont := fs.Bool("c", false, "continue the most recent session for this directory")
	resume := fs.String("resume", "", "continue the session with this id")
	direct := fs.Bool("direct", false, "run the session in this process without a socket other clients can attach to")
	separate := fs.Bool("separate-host", false, "host the session in a separate background process, so leaving the terminal never waits for its work")
	headless := fs.Bool("headless", false, "host the session without a terminal, on a Unix socket")
	stdio := fs.Bool("stdio", false, "with --headless: speak RPC on standard input and output, as axon rpc stdio")
	model := fs.String("model", "", "with --headless or --callosum: model as provider/model")
	effort := fs.String("effort", "", "with --headless or --callosum: thinking level")
	ro := fs.Bool("ro", false, "with --headless: read-only mode; --ro=false turns it off for a resumed session")
	grace := fs.Duration("grace", defaultGrace, "with --headless: idle time with no client before the host exits")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(output, launchUsage)
		fs.PrintDefaults()
		usage(output)
	}
	if err := fs.Parse(args); err != nil {
		return launch{}, err
	}
	l := launch{callosum: *callosum, resume: *resume, direct: *direct, separate: *separate, headless: *headless, stdio: *stdio, model: *model, effort: *effort, grace: *grace}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["ro"] {
		l.readOnly = ro
	}
	fail := func(msg string) (launch, error) {
		err := errors.New(msg)
		_, _ = fmt.Fprintln(output, "axon:", err)
		_, _ = fmt.Fprintln(output, launchUsage)
		return launch{}, err
	}
	switch {
	case fs.NArg() > 0:
		return fail(fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	case *cont && *resume != "":
		return fail("-c and --resume exclude each other")
	case l.callosum && (l.direct || l.separate || l.headless || l.stdio || set["ro"] || set["grace"]):
		return fail("--callosum cannot be combined with Axon host options")
	case l.headless && (l.direct || l.separate):
		return fail("--direct and --separate-host have no effect with --headless")
	case l.direct && l.separate:
		return fail("--direct and --separate-host exclude each other")
	case !l.headless && !l.callosum && (l.stdio || set["model"] || set["effort"] || set["ro"] || set["grace"]):
		return fail("--stdio, --model, --effort, --ro, and --grace need --headless")
	case l.stdio && set["grace"]:
		return fail("--grace applies to the socket host, not --stdio")
	case l.effort != "" && !slices.Contains(config.ThinkingLevels, l.effort):
		return fail(fmt.Sprintf("unknown thinking level %q: use one of %s", l.effort, strings.Join(config.ThinkingLevels, ", ")))
	}
	if *cont {
		l.resume = "last"
	}
	return l, nil
}

func (l launch) options() app.Options {
	return app.Options{Resume: l.resume, Model: l.model, Thinking: l.effort, ReadOnly: l.readOnly}
}

func interactiveCommand(args []string) int {
	l, err := parseLaunch(args, os.Stderr)
	if err != nil {
		return 2
	}
	switch {
	case l.stdio:
		options := l.options()
		if options.Cwd, err = os.Getwd(); err != nil {
			fmt.Fprintln(os.Stderr, "axon:", err)
			return 1
		}
		return rpcStdio(options)
	case l.headless:
		return runHeadless(l.options(), l.grace)
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return runTerminal(sessionTarget{callosum: l.callosum, model: l.model, effort: l.effort, dir: cwd, resume: l.resume, direct: l.direct, separate: l.separate})
}

func runOutcome(err error, answer string) tui.Status {
	switch {
	case errors.Is(err, context.Canceled):
		return tui.Status{}
	case err != nil:
		return tui.Status{State: "error", Msg: err.Error()}
	}
	return tui.Status{State: "done", Msg: answer}
}

// runAnswer keeps only the protocol-sized preview of the latest answer,
// never thinking, tool-call commentary, or an aborted response.
func runAnswer(m *core.Message) string {
	if m == nil || m.StopReason == core.StopAborted || m.StopReason == core.StopError || m.StopReason == core.StopToolCalls {
		return ""
	}
	return tui.StatusText(m.Text())
}

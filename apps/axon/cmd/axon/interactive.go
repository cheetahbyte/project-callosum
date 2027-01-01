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

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func init() {
	commands[""] = interactiveCommand
}

type launch struct {
	resume        string
	model, effort string
	readOnly      bool
}

const launchUsage = `usage: axon [-c | --resume <id>] [--model <provider/model>] [--effort <level>] [--read-only]
       axon <command> [arguments]`

var legacyFlags = []string{"direct", "separate-host", "headless", "stdio", "ro", "grace"}

func parseLaunch(args []string, output io.Writer) (launch, error) {
	fs := flag.NewFlagSet("axon", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Bool("callosum", true, "accepted for compatibility; Axon always uses Callosum")
	cont := fs.Bool("c", false, "continue the most recent Callosum conversation of this directory")
	resume := fs.String("resume", "", "continue the Callosum conversation with this id")
	model := fs.String("model", "", "model as provider/model")
	effort := fs.String("effort", "", "thinking level")
	readOnly := fs.Bool("read-only", false, "start in read-only mode; /ro toggles it")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(output, launchUsage)
		fs.PrintDefaults()
		usage(output)
	}
	if err := fs.Parse(args); err != nil {
		name, undefined := strings.CutPrefix(err.Error(), "flag provided but not defined: -")
		if undefined && slices.Contains(legacyFlags, name) {
			_, _ = fmt.Fprintf(output, "axon: --%s %s\n", name, legacyNote)
		}
		return launch{}, err
	}
	l := launch{resume: *resume, model: *model, effort: *effort, readOnly: *readOnly}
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
	case l.effort != "" && !slices.Contains(config.ThinkingLevels, l.effort):
		return fail(fmt.Sprintf("unknown thinking level %q: use one of %s", l.effort, strings.Join(config.ThinkingLevels, ", ")))
	}
	if *cont {
		l.resume = "last"
	}
	return l, nil
}

func interactiveCommand(args []string) int {
	l, err := parseLaunch(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "axon:", err)
		return 1
	}
	return runTerminal(sessionTarget{model: l.model, effort: l.effort, dir: cwd, resume: l.resume, readOnly: l.readOnly})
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

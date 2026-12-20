package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

const usage = `Usage: callosum [--timeout 5m] "prompt"
       callosum resume [ID ["follow-up"]]
       callosum --ephemeral [--read-only | --allow-write | --allow-native] [--timeout 5m] [--] "prompt"

By default no tools are available. Workspace modes can send file names
and contents to the model. Use --read-only to inspect the current directory
or --allow-write to also create and edit files. Edits persist after exit.
--allow-native additionally grants unrestricted shell execution as your OS
user, including outside this directory. Command output may reach the model.

Ordinary prompts save local history. Use --ephemeral for unsaved runs.
Tool modes require --ephemeral. Set SOMA_URL, SOMA_TOKEN,
SOMA_UPSTREAM and SOMA_MODEL. Use --timeout with a positive duration.`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	ephemeral := flags.Bool("ephemeral", false, "")
	readOnly := flags.Bool("read-only", false, "")
	allowWrite := flags.Bool("allow-write", false, "")
	native := flags.Bool("allow-native", false, "")
	timeout := flags.Duration("timeout", 5*time.Minute, "")
	err := flags.Parse(args)
	if len(args) == 0 || errors.Is(err, flag.ErrHelp) {
		return printUsage(out)
	}
	tools := *readOnly || *allowWrite || *native
	resume := !*ephemeral && flags.Arg(0) == "resume" && args[0] != "--"
	conflict := (*readOnly && *allowWrite) || (*native && (*readOnly || *allowWrite))
	if err != nil || conflict || (tools && !*ephemeral) || *timeout <= 0 || !validArguments(flags.Args(), resume) {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	var id string
	if resume {
		id = flags.Arg(1)
		if flags.NArg() < 3 {
			return inspect(id, out, errOut)
		}
	}
	prompt := flags.Arg(flags.NArg() - 1)
	for _, key := range []string{"SOMA_URL", "SOMA_TOKEN", "SOMA_UPSTREAM", "SOMA_MODEL"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			_, _ = fmt.Fprintf(errOut, "callosum: set %s before running inference\n", key)
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	invoke := inference.Run
	if !*ephemeral {
		invoke = savedInvocation(id, errOut)
	} else if tools {
		open, execute := localtools.Open, inference.RunWithTools
		switch {
		case *native:
			open, execute = localtools.OpenNative, inference.RunNative
			_, _ = fmt.Fprintln(errOut, "callosum: unrestricted native shell enabled for this run")
		case *allowWrite:
			open, execute = localtools.OpenWritable, inference.RunWithWrites
		}
		workspace, err := open(".")
		if err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: cannot open current workspace with requested access")
			return 1
		}
		defer func() { _ = workspace.Close() }()
		invoke = func(ctx context.Context, cfg inference.Config, prompt string, observe inference.Observer) (inference.Result, error) {
			return execute(ctx, cfg, prompt, observe, workspace.Call)
		}
	}
	return stream(ctx, prompt, invoke, out, errOut)
}

type invocation func(context.Context, inference.Config, string, inference.Observer) (inference.Result, error)

func stream(ctx context.Context, prompt string, invoke invocation, out, errOut io.Writer) int {
	cfg := inference.Config{
		Endpoint: os.Getenv("SOMA_URL"), Token: os.Getenv("SOMA_TOKEN"),
		Upstream: os.Getenv("SOMA_UPSTREAM"), Model: os.Getenv("SOMA_MODEL"),
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var writeErr error
	emit := func(s string) {
		if s != "" && writeErr == nil {
			if _, writeErr = io.WriteString(out, s); writeErr != nil {
				cancel()
			}
		}
	}
	observe := func(event inference.Event) {
		if event.Kind == inference.EventText {
			emit(event.Text)
			return
		}
		progress(errOut, event)
	}
	result, err := invoke(ctx, cfg, prompt, observe)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		if _, ok := errors.AsType[*inference.InputError](err); ok {
			return 2
		}
		emit(result.Unstreamed)
		if result.RunID != "" {
			report(errOut, result)
		}
		return 1
	}
	emit(result.Unstreamed)
	report(errOut, result)
	if writeErr != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: could not write response")
		return 1
	}
	switch result.Outcome {
	case inference.OutcomeCompleted:
		return 0
	case inference.OutcomeCancelled:
		return 130
	default:
		return 1
	}
}

func report(w io.Writer, r inference.Result) {
	first := "unknown"
	if r.TimeToFirstText != nil {
		first = r.TimeToFirstText.String()
	}
	usage := "tokens=unknown"
	if u := r.Usage; u != nil {
		usage = fmt.Sprintf("input_tokens=%d output_tokens=%d cache_read=%d cache_write=%d", u.Input, u.Output, u.CacheRead, u.CacheWrite)
	}
	_, _ = fmt.Fprintf(w, "run=%s outcome=%s partial=%t upstream_outcome=%s elapsed=%s ttft=%s %s", r.RunID, r.Outcome, r.Partial, r.Upstream, r.Elapsed, first, usage)
	if r.Requests > 0 {
		_, _ = fmt.Fprintf(w, " requests=%d calls=%d usage_partial=%t", r.Requests, r.ToolCalls, r.UsagePartial)
	}
	if r.FinishReason != "" {
		_, _ = fmt.Fprintf(w, " finish=%q", r.FinishReason)
	}
	_, _ = fmt.Fprintln(w)
	if r.Failure != nil {
		_, _ = fmt.Fprintln(w, "callosum:", r.Failure)
	}
}

func printUsage(out io.Writer) int {
	if _, err := fmt.Fprintln(out, usage); err != nil {
		return 1
	}
	return 0
}

func validArguments(args []string, resume bool) bool {
	if len(args) == 0 || len(args) > 3 || (!resume && len(args) != 1) {
		return false
	}
	for _, arg := range args {
		if strings.TrimSpace(arg) == "" {
			return false
		}
	}
	return true
}

func progress(errOut io.Writer, event inference.Event) {
	switch event.Kind {
	case inference.EventStarted:
		info := event.Run
		_, _ = fmt.Fprintf(errOut, "run=%s request=%s initiator=%s provider=soma upstream=%q model=%q\n", info.RunID, info.RequestID, info.Initiator, info.Upstream, info.Model)
	case inference.EventRequest:
		_, _ = fmt.Fprintf(errOut, "request=%s number=%d\n", event.Request.RequestID, event.Request.Number)
	case inference.EventTool:
		tool := event.Tool
		_, _ = fmt.Fprintf(errOut, "request=%s operation=%s tool=%s phase=%s", tool.RequestID, tool.OperationID, tool.Name, tool.Phase)
		if tool.Outcome != "" {
			_, _ = fmt.Fprintf(errOut, " outcome=%s elapsed=%s truncated=%t", tool.Outcome, tool.Elapsed, tool.Truncated)
		}
		if tool.ShellStatus != "" {
			_, _ = fmt.Fprintf(errOut, " shell_status=%s", tool.ShellStatus)
		}
		if tool.ExitCode != nil {
			_, _ = fmt.Fprintf(errOut, " exit_code=%d", *tool.ExitCode)
		}
		if tool.ChangedPath != "" {
			_, _ = fmt.Fprintf(errOut, " changed=%q", tool.ChangedPath)
		}
		_, _ = fmt.Fprintln(errOut)
	case inference.EventState:
		_, _ = fmt.Fprintf(errOut, "state=%s\n", event.State)
	case inference.EventText:
		return // streamed directly to stdout
	}
}

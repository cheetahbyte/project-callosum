package main

import (
	"context"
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

const usage = `Usage: callosum --ephemeral [--read-only | --allow-write | --allow-native] [--timeout 5m] [--] "prompt"

By default no tools are available. Workspace modes can send file names
and contents to the model. Use --read-only to inspect the current directory
or --allow-write to also create and edit files. Edits persist after exit.
--allow-native additionally grants unrestricted shell execution as your OS
user, including outside this directory. Command output may reach the model.

Stream without saving local history. Set SOMA_URL, SOMA_TOKEN,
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
	if len(args) == 0 || err == flag.ErrHelp {
		fmt.Fprintln(out, usage)
		return 0
	}
	conflict := (*readOnly && *allowWrite) || (*native && (*readOnly || *allowWrite))
	if err != nil || conflict || !*ephemeral || *timeout <= 0 || flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		fmt.Fprintln(errOut, usage)
		return 2
	}
	for _, key := range []string{"SOMA_URL", "SOMA_TOKEN", "SOMA_UPSTREAM", "SOMA_MODEL"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			fmt.Fprintf(errOut, "callosum: set %s before running inference\n", key)
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	invoke := inference.Run
	if *readOnly || *allowWrite || *native {
		open, execute := localtools.Open, inference.RunWithTools
		switch {
		case *native:
			open, execute = localtools.OpenNative, inference.RunNative
			fmt.Fprintln(errOut, "callosum: unrestricted native shell enabled for this run")
		case *allowWrite:
			open, execute = localtools.OpenWritable, inference.RunWithWrites
		}
		workspace, err := open(".")
		if err != nil {
			fmt.Fprintln(errOut, "callosum: cannot open current workspace with requested access")
			return 1
		}
		defer workspace.Close()
		invoke = func(ctx context.Context, cfg inference.Config, prompt string, observe inference.Observer) (inference.Result, error) {
			return execute(ctx, cfg, prompt, observe, workspace.Call)
		}
	}
	return stream(ctx, flags.Arg(0), invoke, out, errOut)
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
		switch event.Kind {
		case inference.EventStarted:
			info := event.Run
			fmt.Fprintf(errOut, "run=%s request=%s initiator=%s provider=soma upstream=%q model=%q\n", info.RunID, info.RequestID, info.Initiator, info.Upstream, info.Model)
		case inference.EventRequest:
			fmt.Fprintf(errOut, "request=%s number=%d\n", event.Request.RequestID, event.Request.Number)
		case inference.EventTool:
			tool := event.Tool
			fmt.Fprintf(errOut, "request=%s operation=%s tool=%s phase=%s", tool.RequestID, tool.OperationID, tool.Name, tool.Phase)
			if tool.Outcome != "" {
				fmt.Fprintf(errOut, " outcome=%s elapsed=%s truncated=%t", tool.Outcome, tool.Elapsed, tool.Truncated)
			}
			if tool.ShellStatus != "" {
				fmt.Fprintf(errOut, " shell_status=%s", tool.ShellStatus)
			}
			if tool.ExitCode != nil {
				fmt.Fprintf(errOut, " exit_code=%d", *tool.ExitCode)
			}
			if tool.ChangedPath != "" {
				fmt.Fprintf(errOut, " changed=%q", tool.ChangedPath)
			}
			fmt.Fprintln(errOut)
		case inference.EventState:
			fmt.Fprintf(errOut, "state=%s\n", event.State)
		case inference.EventText:
			emit(event.Text)
		}
	}
	result, err := invoke(ctx, cfg, prompt, observe)
	if err != nil {
		fmt.Fprintln(errOut, "callosum:", err)
		return 2
	}
	emit(result.Unstreamed)
	report(errOut, result)
	if writeErr != nil {
		fmt.Fprintln(errOut, "callosum: could not write response")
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
	fmt.Fprintf(w, "run=%s outcome=%s partial=%t upstream_outcome=%s elapsed=%s ttft=%s %s", r.RunID, r.Outcome, r.Partial, r.Upstream, r.Elapsed, first, usage)
	if r.Requests > 0 {
		fmt.Fprintf(w, " requests=%d calls=%d usage_partial=%t", r.Requests, r.ToolCalls, r.UsagePartial)
	}
	if r.FinishReason != "" {
		fmt.Fprintf(w, " finish=%q", r.FinishReason)
	}
	fmt.Fprintln(w)
	if r.Failure != nil {
		fmt.Fprintln(w, "callosum:", r.Failure)
	}
}

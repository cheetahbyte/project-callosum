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
)

const usage = `Usage: callosum --ephemeral [--timeout 5m] [--] "prompt"

Stream one response without saving local history. Set SOMA_URL, SOMA_TOKEN,
SOMA_UPSTREAM and SOMA_MODEL. Use --timeout with a positive duration.`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	ephemeral := flags.Bool("ephemeral", false, "")
	timeout := flags.Duration("timeout", 5*time.Minute, "")
	err := flags.Parse(args)
	if len(args) == 0 || err == flag.ErrHelp {
		fmt.Fprintln(out, usage)
		return 0
	}
	if err != nil || !*ephemeral || *timeout <= 0 || flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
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
	return stream(ctx, flags.Arg(0), out, errOut)
}

func stream(ctx context.Context, prompt string, out, errOut io.Writer) int {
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
	result, err := inference.Run(ctx, cfg, prompt, func(event inference.Event) {
		switch event.Kind {
		case inference.EventStarted:
			info := event.Run
			fmt.Fprintf(errOut, "run=%s request=%s initiator=%s provider=soma upstream=%q model=%q\n", info.RunID, info.RequestID, info.Initiator, info.Upstream, info.Model)
		case inference.EventState:
			fmt.Fprintf(errOut, "state=%s\n", event.State)
		case inference.EventText:
			emit(event.Text)
		}
	})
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
	if r.FinishReason != "" {
		fmt.Fprintf(w, " finish=%q", r.FinishReason)
	}
	fmt.Fprintln(w)
	if r.Failure != nil {
		fmt.Fprintln(w, "callosum:", r.Failure)
	}
}

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const assistantFollowUpUsage = `Usage: callosum assistant followup [--request-id ID] [--timeout 30m] [--model M] [--effort E] RESPONSIBILITY_ID "prompt"`

// assistantFollowUpCommand takes only the arguments after "assistant followup".
func assistantFollowUpCommand(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum assistant followup", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Do not echo private arguments on parse errors.
	requestID := flags.String("request-id", "", "")
	timeout := flags.Duration("timeout", defaultTimeout, "")
	model := flags.String("model", "", "")
	effort := flags.String("effort", "", "")
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		return printText(out, assistantFollowUpUsage)
	}
	err := flags.Parse(args)
	pos := flags.Args()
	invalid := false
	flags.Visit(func(f *flag.Flag) { invalid = invalid || strings.TrimSpace(f.Value.String()) == "" })
	if err != nil || invalid || len(pos) != 2 || blank(pos) || *timeout <= 0 {
		_, _ = fmt.Fprintln(errOut, assistantFollowUpUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	rt := hostRuntime()
	var work runtime.AssistantWork
	code := streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		w, result, err := rt.FollowUpResponsibility(ctx, pos[0], pos[1], runtime.ResponsibilityFollowUpOptions{
			Model: choice{model: *model, effort: *effort}.request(inference.Budget{}), RequestID: *requestID, Observe: observe,
		})
		work = w
		return result, err
	}, out, errOut)
	if work.ID != "" {
		_, _ = fmt.Fprintln(errOut, workLine("followup="+work.ID, work))
	}
	return code
}

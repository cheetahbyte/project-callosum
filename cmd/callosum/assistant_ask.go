package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const assistantAskUsage = `Usage: callosum assistant ask NAME "prompt"`

// assistantAsk takes only the arguments after "assistant ask".
func assistantAsk(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		return printText(out, assistantAskUsage)
	}
	if len(args) != 2 || blank(args) {
		_, _ = fmt.Fprintln(errOut, assistantAskUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	rt := hostRuntime()
	var work runtime.AssistantWork
	var ambiguous *runtime.AmbiguousResponsibilitiesError
	code := streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		w, result, err := rt.FollowUpByName(ctx, args[0], args[1], runtime.ResponsibilityFollowUpOptions{Observe: observe})
		work = w
		ambiguous, _ = errors.AsType[*runtime.AmbiguousResponsibilitiesError](err)
		return result, err
	}, out, errOut)
	if ambiguous != nil {
		_, _ = fmt.Fprintln(errOut, "Choose a responsibility with: callosum assistant followup RESPONSIBILITY_ID PROMPT")
		for _, r := range ambiguous.Choices {
			_, _ = fmt.Fprintf(errOut, "responsibility=%s objective=%q\n", r.ID, r.Objective)
		}
	}
	if work.ID != "" {
		_, _ = fmt.Fprintln(errOut, workLine("ask="+work.ID, work))
	}
	return code
}

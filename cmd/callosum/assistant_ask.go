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

func runAssistantAsk(name, prompt string, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	rt := hostRuntime()
	var work runtime.AssistantWork
	var ambiguous *runtime.AmbiguousResponsibilitiesError
	code := streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		w, result, err := rt.FollowUpByName(ctx, name, prompt, runtime.ResponsibilityFollowUpOptions{Observe: observe})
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

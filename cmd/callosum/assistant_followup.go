package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantFollowUpCommand(c assistantFollowUpArgs, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := runtime.RunContext(ctx, assistantValue(c.Timeout))
	defer cancel()
	rt := hostRuntime()
	var work runtime.AssistantWork
	code := streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		w, result, err := rt.FollowUpResponsibility(ctx, c.ID, c.Prompt, runtime.ResponsibilityFollowUpOptions{
			Model: choice{model: assistantValue(c.Model), effort: assistantValue(c.Effort)}.request(inference.Budget{}), RequestID: assistantValue(c.RequestID), Observe: observe,
		})
		work = w
		return result, err
	}, out, errOut)
	if work.ID != "" {
		_, _ = fmt.Fprintln(errOut, workLine("followup="+work.ID, work))
	}
	return code
}

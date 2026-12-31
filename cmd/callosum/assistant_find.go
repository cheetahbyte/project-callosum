package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func assistantFind(c assistantFindArgs, out, errOut io.Writer) int {
	opt := runtime.AssistantFindOptions{AssistantName: assistantValue(c.Assistant), Limit: c.Limit, Query: c.Query}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	result, err := hostRuntime().FindAssistantWork(ctx, opt)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		if _, ok := errors.AsType[*inference.InputError](err); ok {
			return 2
		}
		return 1
	}
	if len(result.Matches) == 0 {
		return printText(out, "No matching assistant work in this checkout.")
	}
	for _, m := range result.Matches {
		if _, err := fmt.Fprintf(out, "assistant=%s name=%q responsibility=%s work=%q run=%s conversation=%s started=%s outcome=%s objective_match=%t answer_match=%t\n",
			m.AssistantID, m.AssistantName, m.ResponsibilityID, m.WorkID, m.RunID, m.ConversationID,
			m.StartedAt.Format(time.RFC3339Nano), m.Outcome, m.ObjectiveMatched, m.AnswerMatched); err != nil {
			return 1
		}
	}
	if result.Truncated {
		return printText(out, "truncated=true")
	}
	return 0
}

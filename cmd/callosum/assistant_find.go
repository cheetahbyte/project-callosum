package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const assistantFindUsage = `Usage: callosum assistant find [--assistant NAME] [--limit N] QUERY

Search saved responsibility objectives and answers in this checkout.
Print run and conversation links, not the matched text. Default limit: 20.`

// assistantFind handles the arguments after "assistant find".
func assistantFind(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("assistant find", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // A parse error may contain a private query.
	var opt runtime.AssistantFindOptions
	flags.Func("assistant", "", func(name string) error {
		if name == "" {
			return errors.New("assistant name is empty")
		}
		opt.AssistantName = name
		return nil
	})
	flags.IntVar(&opt.Limit, "limit", 0, "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return printText(out, assistantFindUsage)
	} else if err != nil || flags.NArg() != 1 {
		_, _ = fmt.Fprintln(errOut, assistantFindUsage)
		return 2
	}
	opt.Query = flags.Arg(0)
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

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func eventCommand(args []string, out, diag io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rt := hostRuntime()
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var value any
	var err error
	switch args[0] {
	case "on-event":
		var rule runtime.EventRuleOptions
		flags.Func("source", "", func(s string) error { rule.Sources = append(rule.Sources, s); return nil })
		flags.StringVar(&rule.Kind, "kind", "", "")
		flags.StringVar(&rule.Subject, "subject", "", "")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 1 || flags.Arg(0) == "" || len(rule.Sources) == 0 || rule.Kind == "" {
			return eventUsage(diag)
		}
		value, err = rt.AddEventRule(ctx, flags.Arg(0), rule)
	case "event-rules":
		if len(args) != 1 {
			return eventUsage(diag)
		}
		rows, listErr := rt.EventRules(ctx)
		if rows == nil {
			rows = []runtime.EventRule{}
		}
		value, err = rows, listErr
	case "remove-event-rule":
		if len(args) != 2 || args[1] == "" {
			return eventUsage(diag)
		}
		err = rt.RemoveEventRule(ctx, args[1])
		value = map[string]string{"removed": args[1]}
	case "events":
		limit := flags.Int("limit", 50, "")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
			return eventUsage(diag)
		}
		rows, listErr := rt.EventDeliveries(ctx, *limit)
		value, err = eventReceipts(rows), listErr
	case "watch-build":
		if len(args) != 2 || args[1] == "" {
			return eventUsage(diag)
		}
		rows, watchErr := rt.WatchBuildJob(ctx, args[1], runtime.EventOptions{})
		value, err = eventReceipts(rows), watchErr
	}
	if err != nil {
		return shown(err, diag)
	}
	return writeJSON(value, out, diag)
}

func eventUsage(diag io.Writer) int {
	_, _ = fmt.Fprintln(diag, assistantUsage)
	return 2
}

func eventReceipts(rows []runtime.EventDelivery) []runtime.EventDelivery {
	if rows == nil {
		return []runtime.EventDelivery{}
	}
	for i := range rows {
		rows[i].Link = ""
		rows[i].Summary = ""
	}
	return rows
}

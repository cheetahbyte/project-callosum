package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func eventCommand(sub string, c *assistantCLI, out, diag io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rt := hostRuntime()
	var value any
	var err error
	switch sub {
	case "on-event":
		event := c.OnEvent
		value, err = rt.AddEventRule(ctx, event.ID, runtime.EventRuleOptions{Sources: event.Source, Kind: event.Kind, Subject: event.Subject})
	case "event-rules":
		rows, listErr := rt.EventRules(ctx)
		if rows == nil {
			rows = []runtime.EventRule{}
		}
		value, err = rows, listErr
	case "remove-event-rule":
		err = rt.RemoveEventRule(ctx, c.RemoveEventRule.RuleID)
		value = map[string]string{"removed": c.RemoveEventRule.RuleID}
	case "events":
		rows, listErr := rt.EventDeliveries(ctx, c.Events.Limit)
		value, err = eventReceipts(rows), listErr
	case "watch-build":
		rows, watchErr := rt.WatchBuildJob(ctx, c.WatchBuild.JobID, runtime.EventOptions{})
		value, err = eventReceipts(rows), watchErr
	}
	if err != nil {
		return shown(err, diag)
	}
	return writeJSON(value, out, diag)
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

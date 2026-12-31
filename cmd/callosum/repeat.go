package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func repeatCommand(sub string, c assistantRepeatArgs, unrepeatID string, out, errOut io.Writer) int {
	rt := hostRuntime()
	if sub == "serve" {
		return serveRepeats(rt, errOut)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	var err error
	var schedules []runtime.RepeatSchedule
	switch sub {
	case "repeat":
		var saved runtime.RepeatSchedule
		saved, err = rt.Repeat(ctx, c.ID, c.Every, c.Timeout)
		schedules = append(schedules, saved)
	case "unrepeat":
		err = rt.Unrepeat(ctx, unrepeatID)
		if err == nil {
			_, err = fmt.Fprintln(out, "schedule=removed")
		}
	case "repeats":
		schedules, err = rt.Repeats(ctx)
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	for _, s := range schedules {
		if _, err := fmt.Fprintf(out, "responsibility=%s every=%s timeout=%s next=%s last_trigger=%s status=%s\n",
			s.ResponsibilityID, s.Every, s.Timeout, s.NextAt.UTC().Format(time.RFC3339Nano),
			orElse(s.LastTriggerID, "none"), orElse(s.LastStatus, "none")); err != nil {
			return 1
		}
	}
	return 0
}

func serveRepeats(rt *runtime.Runtime, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := rt.ServeRepeats(ctx, func(e runtime.RepeatEvent) {
		_, _ = fmt.Fprintf(errOut, "check status=%s responsibility=%s trigger=%s run=%s\n",
			e.Status, e.ResponsibilityID, orElse(e.TriggerID, "none"), orElse(e.RunID, "none"))
	})
	if err != nil && (ctx.Err() == nil || !errors.Is(err, context.Canceled)) {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	return 0
}

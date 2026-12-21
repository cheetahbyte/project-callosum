package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func repeatCommand(args []string, out, errOut io.Writer) int {
	sub := args[0]
	flags := flag.NewFlagSet(sub, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var every, timeout time.Duration
	if sub == "repeat" {
		flags.DurationVar(&every, "every", 0, "")
		flags.DurationVar(&timeout, "timeout", 0, "")
	}
	want := 0
	if sub == "repeat" || sub == "unrepeat" {
		want = 1
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != want || blank(flags.Args()) ||
		sub == "repeat" && (every <= 0 || timeout <= 0) {
		_, _ = fmt.Fprintln(errOut, assistantUsage)
		return 2
	}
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
		saved, err = rt.Repeat(ctx, flags.Arg(0), every, timeout)
		schedules = append(schedules, saved)
	case "unrepeat":
		err = rt.Unrepeat(ctx, flags.Arg(0))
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

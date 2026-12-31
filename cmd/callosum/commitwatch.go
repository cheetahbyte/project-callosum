package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func commitWatchCommand(c assistantTriggerWatchArgs, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var writeErr error
	err := hostRuntime().WatchCommits(ctx, c.ID, runtime.CommitWatchOptions{Timeout: assistantValue(c.Timeout)}, func(e runtime.CommitWatchEvent) {
		if writeErr == nil {
			writeErr = printCommitEvent(out, errOut, e)
			if writeErr != nil {
				stop()
			}
		}
	})
	if writeErr != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: could not write commit watch output")
		return 1
	}
	if err != nil && (ctx.Err() == nil || !errors.Is(err, context.Canceled)) {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	return 0
}

func printCommitEvent(out, errOut io.Writer, e runtime.CommitWatchEvent) error {
	if e.Status == "watching" {
		_, err := fmt.Fprintf(errOut, "status=watching head=%s\n", e.Head)
		return err
	}
	if _, err := fmt.Fprintf(errOut, "status=%s head=%s responsibility=%s trigger=%s run=%s conversation=%s outcome=%s\n",
		e.Status, e.Head, e.Work.ResponsibilityID, orElse(e.Work.ID, "none"), orElse(e.Work.RunID, "none"),
		orElse(e.Work.ConversationID, "none"), orElse(e.Work.Outcome, "none")); err != nil {
		return err
	}
	if e.Err != nil {
		_, err := fmt.Fprintln(errOut, "callosum:", errText(e.Err))
		return err
	}
	if e.Result.Failure != nil {
		_, err := fmt.Fprintln(errOut, "callosum:", e.Result.Failure)
		return err
	}
	if e.Result.Text != "" {
		_, err := fmt.Fprintln(out, e.Result.Text)
		return err
	}
	return nil
}

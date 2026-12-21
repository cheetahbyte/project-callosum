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

func watchCommand(args []string, out, errOut io.Writer) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(errOut, assistantUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := hostRuntime().WatchAssistantResults(ctx, func(w runtime.AssistantResult) error {
		_, err := fmt.Fprintf(out, "assistant=%s responsibility=%s trigger=%q run=%s conversation=%s outcome=%s\n",
			w.AssistantID, w.ResponsibilityID, w.TriggerID, w.RunID, w.ConversationID, w.Outcome)
		return err
	})
	if err != nil && (ctx.Err() == nil || !errors.Is(err, context.Canceled)) {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	return 0
}

package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// assistantInbox renders the runtime's checkout-scoped digest without reading
// the linked conversation or starting work.
func assistantInbox(rt *runtime.Runtime, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	items, err := rt.AssistantInbox(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	if len(items) == 0 {
		return printText(out, "No assistant work in this checkout.")
	}
	for _, w := range items {
		run, conversation := w.RunID, w.ConversationID
		if run == "" {
			run, conversation = "none", "none"
		}
		if _, err := fmt.Fprintf(out, "assistant=%s name=%q responsibility=%s trigger=%q triggered=%s run=%s conversation=%s outcome=%s live=%t\n",
			w.AssistantID, w.AssistantName, w.ResponsibilityID, w.TriggerID, w.TriggeredAt.Format(time.RFC3339Nano), run, conversation, w.Outcome, w.Live); err != nil {
			return 1
		}
	}
	return 0
}

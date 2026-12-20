package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// steer records message as steering for a live run in this workspace and
// reports it. It contacts no model.
func steer(runID, message, requestID string, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, cwd, err := openHistory(ctx)
	if err == nil {
		defer func() { _ = store.Close() }()
		var rec history.SteerReceipt
		if rec, err = store.Steer(ctx, cwd, runID, message, requestID); err == nil {
			reportSteering(errOut, rec)
			return 0
		}
	}
	_, _ = fmt.Fprintf(errOut, "callosum: cannot steer run %s: %v; nothing was recorded\n", runID, err)
	return 1
}

func reportSteering(w io.Writer, rec history.SteerReceipt) {
	if rec.Duplicate {
		_, _ = fmt.Fprintf(w, "steering=%s run=%s conversation=%s state=%s request=%s\n",
			rec.ID, rec.RunID, rec.ConversationID, rec.State, orElse(rec.RequestID, "none"))
		_, _ = fmt.Fprintln(w, "callosum: the request ID was already accepted as this steering; nothing new was recorded")
		return
	}
	inFlight := rec.InFlight
	if inFlight == "operation" {
		inFlight = fmt.Sprintf("operation:%s tool=%s", rec.OperationID, rec.Tool)
	}
	_, _ = fmt.Fprintf(w, "steering=%s run=%s conversation=%s state=%s in_flight=%s\n", rec.ID, rec.RunID, rec.ConversationID, rec.State, inFlight)
	_, _ = fmt.Fprintln(w, "callosum: the run applies it at its next safe boundary, before its next model request; "+
		"a tool call or final reply based on the old objective will not start or complete")
}

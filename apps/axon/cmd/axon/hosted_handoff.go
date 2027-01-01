package main

import (
	"context"
	"errors"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) hostedHandoff(args string) {
	if a.refuseBusy("/handoff") {
		return
	}
	c, ok := capability[handoffControls](a, "/handoff")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		// This waits for inference, not just for the host to accept the RPC.
		// Esc aborts the operation; disconnect also ends the client wait.
		result, err := c.Handoff(context.WithoutCancel(ctx), args)
		if err != nil {
			var rpcErr *terminalapi.Error
			if errors.As(err, &rpcErr) && (rpcErr.Code == "cancelled" || rpcErr.Code == "operation_failed") {
				return nil, nil // already shown by the operation notification
			}
			return nil, err
		}
		return func() {
			a.notice(tui.StyleDim, "Handoff written to "+result.Path+".")
			// Use a heading so generated text can never be interpreted as a
			// local slash command when submitted to the new host.
			text := "# Continue from this handoff\n\n" + result.Text
			a.switchTo = &hostedSwitch{prompt: text}
		}, nil
	})
}

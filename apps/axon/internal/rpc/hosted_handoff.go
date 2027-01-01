package rpc

import (
	"context"
	"encoding/json"
	"os"
)

type handoffParams struct {
	Instructions string `json:"instructions,omitempty"`
}

// Handoff generates a handoff document in the current session. While it runs,
// operation_started supplies the operation ID for Abort; the reply carries the
// document only on success. Canceling the wait does not itself abort the host.
func (c *Client) Handoff(ctx context.Context, instructions string) (HandoffResult, error) {
	_, raw, err := c.call(ctx, "handoff", handoffParams{Instructions: instructions})
	if err != nil {
		return HandoffResult{}, err
	}
	var result HandoffResult
	err = json.Unmarshal(raw, &result)
	return result, err
}

func (d *driver) handoff(r request) *protocolError {
	var p handoffParams
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if len(p.Instructions) > maxText {
		return invalidParams("Handoff instructions may not exceed 1 MiB.")
	}
	if d.sess.Gate == nil {
		return invalidParams("Handoff requires a developer session.")
	}
	if d.active != nil {
		return problem("busy", "Wait for the current run to finish before /handoff.")
	}
	if children := d.sess.Subagents; children != nil && children.Running() != 0 {
		return problem("busy", "Wait for running agents to finish before /handoff, so the document includes their results.")
	}

	// Defer the reply without blocking the dispatcher: the usual operation
	// events keep the attachment responsive and make Esc work as for a run.
	origin, sess := d.current, d.sess
	var result HandoffResult
	op := d.launch("handoff", 0, func(ctx context.Context) error {
		path, err := sess.Handoff(ctx, p.Instructions)
		if err != nil {
			return err
		}
		text, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		result = HandoffResult{Path: path, Text: string(text)}
		return err
	}, nil)
	// The dispatcher receives op.done before settlement, so the document and
	// the final outcome (including a late abort) are both available here.
	op.onSettled = func(err *protocolError) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if err != nil {
			d.sendToLocked(origin, replyError(r.ID, err))
		} else {
			d.sendToLocked(origin, replyResult(r.ID, result))
		}
	}
	return nil
}

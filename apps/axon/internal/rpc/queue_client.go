package rpc

import (
	"context"
	"encoding/json"
	"fmt"
)

type orderedReply func(int64, json.RawMessage, *Error)

// QueueInput submits steering or a follow-up. Notifications delivers the reply's
// callback before any delivery or finish that follows it on the wire. The
// caller must keep consuming Notifications while this call runs.
func (c *Client) QueueInput(ctx context.Context, opID, text string, images []ImageParam, followUp bool, done func(int64, error)) error {
	method := "steer"
	if followUp {
		method = "follow_up"
	}
	return c.callInOrder(ctx, method, struct {
		OperationID string       `json:"operation_id"`
		Text        string       `json:"text,omitempty"`
		Images      []ImageParam `json:"images,omitempty"`
	}{opID, text, images}, func(id int64, _ json.RawMessage, err *Error) {
		if err != nil {
			done(id, err)
		} else {
			done(id, nil)
		}
	})
}

// TakeQueuedInOrder delivers its callback on Notifications, before any
// operation finish that follows the reply on the wire.
func (c *Client) TakeQueuedInOrder(ctx context.Context, opID string, done func([]int64, []string, error)) error {
	return c.callInOrder(ctx, "take_queued", operationResult{opID}, func(_ int64, result json.RawMessage, replyErr *Error) {
		if replyErr != nil {
			done(nil, nil, replyErr)
			return
		}
		var out struct {
			RequestIDs []int64  `json:"request_ids"`
			Texts      []string `json:"texts"`
		}
		if err := json.Unmarshal(result, &out); err != nil {
			done(nil, nil, fmt.Errorf("rpc: decode take_queued: %w", err))
			return
		}
		done(out.RequestIDs, out.Texts, nil)
	})
}

func (c *Client) callInOrder(ctx context.Context, method string, params any, reply orderedReply) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once sent, wait for the definitive reply or a disconnect. A timeout
	// after the write would leave ownership of the submitted draft ambiguous.
	_, _, err := c.callWith(context.WithoutCancel(ctx), method, params, nil, reply)
	return err
}

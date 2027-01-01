package client

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	asideAcceptTimeout = 15 * time.Second
	asideCancelTimeout = 5 * time.Second
)

func (c *Client) Aside(ctx context.Context, conversationID, question string) (View, error) {
	if conversationID == "" {
		return View{}, errors.New("empty conversation ID")
	}
	if err := ctx.Err(); err != nil {
		return View{}, err
	}
	run, err := c.startAside(ctx, StartRequest{RequestID: NewRequestID(), Prompt: question, ConversationID: conversationID, Aside: true})
	if err != nil {
		return View{}, errors.Join(ctx.Err(), err)
	}
	view, err := c.Follow(ctx, run.RunID, Latest(), func(Frame) error { return nil })
	if err == nil {
		return view, nil
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), asideCancelTimeout)
	defer cancel()
	if _, stopErr := c.Cancel(stop, run.RunID); stopErr != nil {
		err = errors.Join(err, fmt.Errorf("cancel side question %s: %w", run.RunID, stopErr))
	}
	return view, err
}

func (c *Client) startAside(ctx context.Context, req StartRequest) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), asideAcceptTimeout)
	defer cancel()
	try, stop := context.WithTimeout(ctx, asideAcceptTimeout/2)
	resp, err := c.Start(try, req)
	stop()
	var refused *Error
	if err != nil && !errors.As(err, &refused) && !errors.Is(err, ErrUnavailable) {
		resp, err = c.Start(ctx, req)
	}
	if err == nil && resp.Run.RunID == "" {
		err = errors.New("the host did not identify the run")
	}
	return resp.Run, err
}

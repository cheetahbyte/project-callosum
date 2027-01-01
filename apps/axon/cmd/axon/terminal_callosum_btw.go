package main

import (
	"context"
	"errors"

	"github.com/cheetahbyte/axon/internal/core"
)

var _ asideControls = (*callosumSession)(nil)

func (s *callosumSession) Aside(ctx context.Context, question string) (string, core.Usage, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", core.Usage{}, errCallosumClosed
	}
	id := s.state.SessionID
	if id == "" {
		s.mu.Unlock()
		return "", core.Usage{}, errors.New("this conversation has no messages to ask about yet; nothing was sent")
	}
	s.watch.Add(1)
	s.mu.Unlock()
	defer s.watch.Done()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	view, err := s.c.Aside(ctx, id, question)
	if err != nil {
		return "", core.Usage{}, err
	}
	if view.Result == nil {
		return "", core.Usage{}, errors.New("the side question ended without a result")
	}
	var usage core.Usage
	if u := view.Result.Usage; u != nil {
		usage = core.Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	}
	outcome, _, failure := callosumOutcome(view.Result)
	switch {
	case failure != nil:
		return "", usage, errors.New(failure.Message)
	case outcome != "completed":
		return "", usage, errors.New("the side question was cancelled")
	case view.Text == "":
		return "", usage, errors.New("the model returned no answer")
	}
	return view.Text, usage, nil
}

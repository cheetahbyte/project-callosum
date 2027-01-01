package main

import (
	"context"
	"fmt"

	"github.com/cheetahbyte/project-callosum/client"
)

var _ contextControls = (*callosumSession)(nil)

func (s *callosumSession) Context(ctx context.Context) (*client.ContextUsage, error) {
	s.mu.Lock()
	id := s.state.SessionID
	s.mu.Unlock()
	if id == "" {
		return nil, nil
	}
	usage, err := s.c.ContextUsage(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read the conversation's context: %w", err)
	}
	return &usage, nil
}

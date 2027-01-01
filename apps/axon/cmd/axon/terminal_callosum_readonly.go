package main

import (
	"context"
	"errors"
)

var _ readOnlyControls = (*callosumSession)(nil)

func (s *callosumSession) SetReadOnly(_ context.Context, readOnly bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return errCallosumClosed
	case s.starting || s.state.Running:
		return errors.New("wait for the Callosum turn to finish before changing read-only mode")
	case s.unsure != nil:
		return errors.New("the host may have accepted the last prompt; send it again to confirm it before changing read-only mode")
	}
	s.state.ReadOnly = readOnly
	return nil
}

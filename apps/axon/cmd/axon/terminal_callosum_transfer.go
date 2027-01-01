package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

var (
	_ compactControls = (*callosumSession)(nil)
	_ handoffControls = (*callosumSession)(nil)
)

type callosumTransfer struct {
	id     string
	cancel context.CancelFunc
}

func (s *callosumSession) Compact(ctx context.Context, instructions string) error {
	return s.transferring(ctx, "compact", func(ctx context.Context, id string) error {
		done, err := s.c.Compact(ctx, id, client.TransferRequest{Instructions: instructions})
		if err == nil {
			s.send(callosumEvent(core.Event{Kind: core.EvNotice, Text: fmt.Sprintf(
				"Context compacted from %s to %s. The full conversation stays saved.", contextSize(done.BeforeBytes), contextSize(done.AfterBytes))}))
		}
		return err
	}, nil)
}

func (s *callosumSession) Handoff(ctx context.Context, instructions string, done func(terminalapi.HandoffResult, error)) error {
	var result terminalapi.HandoffResult
	return s.transferring(ctx, "handoff", func(ctx context.Context, id string) error {
		text, err := s.c.SummarizeHandoff(ctx, id, client.TransferRequest{Instructions: instructions})
		result = terminalapi.HandoffResult{Source: id, Text: text}
		return err
	}, func(err error) { done(result, err) })
}

func (s *callosumSession) transferring(ctx context.Context, kind string, run func(ctx context.Context, conversation string) error, done func(error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	op := kind + "-" + client.NewRequestID()
	s.mu.Lock()
	conversation := s.state.SessionID
	var refused error
	switch {
	case s.closed:
		refused = errCallosumClosed
	case s.starting || s.state.Running:
		refused = errors.New("a Callosum run is still active; nothing was sent")
	case s.unsure != nil:
		refused = errors.New("the host may have accepted the last prompt; send it again to confirm it first")
	case conversation == "":
		refused = errors.New("this conversation has no messages yet; nothing was sent")
	}
	if refused != nil {
		s.mu.Unlock()
		return refused
	}
	s.state.Running, s.state.OperationID = true, &op
	s.transfer = callosumTransfer{id: op, cancel: cancel}
	s.watch.Add(1)
	s.mu.Unlock()
	defer s.watch.Done()
	defer context.AfterFunc(s.ctx, cancel)()

	s.send(terminalapi.Notification{Type: "operation_started", OpStarted: &terminalapi.OperationStarted{OperationID: op, Kind: kind}})
	err := run(ctx, conversation)
	fin := &terminalapi.OperationFinished{OperationID: op, Outcome: "completed"}
	if err != nil {
		fin.Outcome, fin.Error = "failed", &terminalapi.Error{Code: "operation_failed", Message: err.Error()}
		if ctx.Err() != nil {
			fin.Outcome, fin.Error = "aborted", &terminalapi.Error{Code: "cancelled", Message: "cancelled"}
		}
	}
	s.mu.Lock()
	s.state.Running, s.state.OperationID, s.transfer = false, nil, callosumTransfer{}
	s.mu.Unlock()
	s.send(terminalapi.Notification{Type: "operation_finished", OpFinished: fin})
	if done != nil {
		s.send(terminalapi.Notification{ApplyReply: func() { done(err) }})
	}
	return nil
}

func (s *callosumSession) abortTransfer(opID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.transfer.id == "" || s.transfer.id != opID {
		return false
	}
	s.transfer.cancel()
	return true
}

func contextSize(bytes int) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f KiB", float64(bytes)/1024)
}

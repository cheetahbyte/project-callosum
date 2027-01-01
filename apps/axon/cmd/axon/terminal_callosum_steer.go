package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

// callosumSettleWait bounds asking the host what became of the corrections
// of a run that ended.
const callosumSettleWait = 5 * time.Second

// callosumSteer is a correction that the host accepted.
type callosumSteer struct {
	id  int64  // the terminal's
	ref string // the host's
	req client.SteerRequest
	q   core.QueuedMessage
}

var _ steerControls = (*callosumSession)(nil)

// QueueInput sends q to the run as steering. steerMu is held until the
// terminal has been told, so that it learns of the acceptance before the
// delivery and the end of the run, whichever order the host reports them in.
func (s *callosumSession) QueueInput(ctx context.Context, opID string, q core.QueuedMessage, done func(int64, error)) error {
	if q.FollowUp || len(q.DisplayImages) > 0 {
		return errors.New("Callosum takes only text corrections during a run; nothing was sent") //nolint:staticcheck // Callosum is a name.
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errCallosumClosed
	}
	s.watch.Add(1)
	s.mu.Unlock()
	defer s.watch.Done()

	s.steerMu.Lock()
	defer s.steerMu.Unlock()
	s.mu.Lock()
	active := s.state.Running && s.state.OperationID != nil && *s.state.OperationID == opID
	s.mu.Unlock()
	if !active {
		return errors.New("the run has ended; the correction was not sent")
	}
	req := client.SteerRequest{RequestID: client.NewRequestID(), Message: q.Text}
	if s.unsureSteer != nil && s.unsureSteer.Message == q.Text {
		req = *s.unsureSteer
	}
	resp, unsure, err := s.steer(ctx, opID, req)
	s.unsureSteer = nil
	if unsure {
		s.unsureSteer = &req
		return fmt.Errorf("the host may have accepted the correction; send the same text again during this run to confirm it without applying it twice: %w", err)
	}
	if err != nil {
		return err
	}
	if resp.State == "undelivered" {
		return errors.New("the run ended before it took the correction")
	}
	s.lastSteer++
	st := callosumSteer{id: s.lastSteer, ref: resp.SteeringID, req: req, q: q}
	s.send(terminalapi.Notification{ApplyReply: func() { done(st.id, nil) }})
	if resp.State == "delivered" {
		s.sendDelivered(st)
	} else {
		s.steers = append(s.steers, st)
	}
	return nil
}

func (s *callosumSession) steer(ctx context.Context, runID string, req client.SteerRequest) (client.SteerResponse, bool, error) {
	return callosumResend(ctx, s.ctx, func(ctx context.Context) (client.SteerResponse, error) { return s.c.Steer(ctx, runID, req) })
}

func (s *callosumSession) sendDelivered(st callosumSteer) {
	q := st.q
	q.RequestID = st.id
	s.send(callosumEvent(core.Event{Kind: core.EvDelivered, Queued: &q}))
}

// steered reports that the host gave the model the correction ref. One that
// another client sent is unknown here.
func (s *callosumSession) steered(ref string) {
	s.steerMu.Lock()
	defer s.steerMu.Unlock()
	for i, st := range s.steers {
		if st.ref == ref {
			s.steers = append(s.steers[:i:i], s.steers[i+1:]...)
			s.sendDelivered(st)
			return
		}
	}
}

// endSteering ends the run's steering and returns the corrections that the
// model did not get. Delivery events can be lost in a reconnect, so it asks
// the host about each one left, by repeating its request.
func (s *callosumSession) endSteering(runID string) []int64 {
	s.steerMu.Lock()
	defer s.steerMu.Unlock()
	s.mu.Lock()
	s.state.Running, s.state.OperationID = false, nil
	s.mu.Unlock()
	steers := s.steers
	s.steers, s.unsureSteer = nil, nil
	ctx, cancel := context.WithTimeout(s.ctx, callosumSettleWait)
	defer cancel()
	var back []int64
	unknown := false
	for _, st := range steers {
		resp, _, err := s.steer(ctx, runID, st.req)
		if err == nil && resp.State == "delivered" {
			s.sendDelivered(st)
			continue
		}
		unknown = unknown || err != nil || resp.State != "undelivered"
		back = append(back, st.id)
	}
	if unknown {
		s.send(callosumEvent(core.Event{Kind: core.EvNotice, Text: "It is unknown whether the run received every correction. Check its work before sending the returned text again."}))
	}
	return back
}

// callosumResend sends a request, and once more when the first attempt may
// have been accepted. unsure reports that it still may have been.
func callosumResend[T any](ctx, session context.Context, send func(context.Context) (T, error)) (resp T, unsure bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(session, cancel)()
	try, stop := context.WithTimeout(ctx, callosumFirstTry)
	resp, err = send(try)
	stop()
	var refused *client.Error
	if err == nil || errors.As(err, &refused) || errors.Is(err, client.ErrUnavailable) {
		return resp, false, err
	}
	resp, err = send(ctx)
	return resp, err != nil, err
}

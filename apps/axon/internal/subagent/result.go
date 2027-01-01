package subagent

import "context"

type resultState uint8

const (
	resultOpen resultState = iota
	resultHeld
	resultHeldConsumed
	resultConsumed
	resultReleased
)

// A run outlives resume only while its registered callers still need it.
type runState struct {
	status     runStatus
	result     resultState
	waiters    int
	final      string
	completion view
	background bool
	question   *question
	changed    chan struct{}
	cancel     context.CancelFunc
	ctx        context.Context // owner lifetime, including while its tool calls wait
}

func (c *child) begin(s *slots, foreground bool) (queued bool) {
	c.runState = &runState{status: statusQueued, result: resultOpen, changed: make(chan struct{})}
	if s.tryAcquire() {
		c.acquired()
	}
	if foreground {
		c.wait()
	}
	return c.status == statusQueued
}

func (r *runState) acquired() { r.status = statusRunning }

func (r *runState) asked(s *slots) {
	r.release(s)
	r.status = statusWaiting
}

func (r *runState) answered(s *slots, goOn bool) (wait bool) {
	r.status = statusQueued
	if goOn && s.tryAcquire() {
		r.acquired()
	}
	return r.status == statusQueued && goOn
}

func (c *child) end(s *slots, status runStatus, final string) (unclaimed bool) {
	r := c.runState
	r.release(s)
	r.status = status
	r.completion = c.view()
	if r.waiters > 0 {
		r.result, r.final = resultHeld, final
		return false
	}
	r.result = resultReleased
	return true
}

func (r *runState) release(s *slots) {
	if r.status == statusRunning {
		s.release()
	}
}

func (r *runState) wait() { r.waiters++ }

func (r *runState) take() (final string, held bool) {
	final, held = r.final, r.result == resultHeld || r.result == resultHeldConsumed
	r.waiters--
	r.result = resultHeldConsumed
	if r.waiters == 0 {
		r.result, r.final = resultConsumed, ""
	}
	return final, held
}

func (r *runState) claim() {
	if !live(r.status) {
		switch r.result {
		case resultHeld:
			r.result = resultHeldConsumed
		case resultReleased:
			r.result = resultConsumed
		case resultOpen, resultHeldConsumed, resultConsumed:
			// Open and consumed results stay as they are.
		}
	}
}

func (r *runState) broadcast() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *runState) stop() bool {
	if !live(r.status) || r.cancel == nil {
		return false
	}
	r.cancel()
	return true
}

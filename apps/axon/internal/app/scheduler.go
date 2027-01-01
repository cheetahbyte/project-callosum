package app

import (
	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/subagent"
)

// Action is what the session does next once it is idle.
type Action int

const (
	// ActNone means something the caller did not name is queued; it starts no run.
	ActNone Action = iota
	// ActContinue tells the caller to run Agent.Continue to deliver what is queued.
	ActContinue
	// ActGate tells the caller to run Agent.FinishPending for the gate that waited for subagents.
	ActGate
	// ActWait means subagents run and nothing from the named sources is queued.
	ActWait
	// ActDone means nothing runs, nothing is queued, and the gate fired or does not wait.
	ActDone
)

// Scheduler decides what an idle session does next; its callers run it.
// It is used from one goroutine: the driver's loop.
type Scheduler struct {
	agent     *agent.Agent
	subagents *subagent.Manager
	fired     bool // the waiting gate fired since the last subagent wake
}

// RunEnded reports the end of a run of the agent. After a run that ended
// without error, the questions it saw and left unanswered are declined.
func (s *Scheduler) RunEnded(err error) {
	if err == nil {
		s.subagents.ParentIdle()
	}
}

// SubagentWoke reports that a child ended, asked, or had a question declined,
// which lets a gate that waited for subagents fire again.
func (s *Scheduler) SubagentWoke() { s.fired = false }

// Next is what to do with the session idle, continuing for messages queued
// from sources.
func (s *Scheduler) Next(sources ...string) Action {
	return s.Decide(true, sources...)
}

// Decide makes one scheduling decision. With run false it reports pending work
// without claiming a gate: a failed RPC run waits for a new wake to retry.
func (s *Scheduler) Decide(run bool, sources ...string) Action {
	// Running is read first: a child's end queues its notification before it
	// lowers the count, under one lock, so a count of zero read first means
	// every notification is already visible to QueuedFrom.
	running := s.subagents.Running()
	if s.agent.QueuedFrom(sources...) > 0 {
		return ActContinue
	}
	if running > 0 {
		return ActWait
	}
	// A background exit never holds the gate back: interactive mode delivers
	// it first, and axon ask never acts on one.
	_, followUps := s.agent.PendingCounts()
	if s.agent.Queued()-s.agent.QueuedFrom("background") > 0 || followUps > 0 {
		return ActNone
	}
	if s.agent.GateWaits() && !s.fired {
		if run {
			s.fired = true
		}
		return ActGate
	}
	return ActDone
}

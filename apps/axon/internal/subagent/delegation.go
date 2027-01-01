package subagent

import (
	"context"

	"github.com/cheetahbyte/axon/internal/check"
	"github.com/cheetahbyte/axon/internal/core"
)

// delegation binds every leaf operation to the lead's log and namespace.
func (m *Manager) delegation(c *child, l launch, scope []core.Tool, system string) *Manager {
	o := m.o
	o.ParentLog = l.log
	o.Tools = scope
	o.ParentSystem = func() string { return system }
	o.ParentModel = func() (string, string) { return l.pc.Name + "/" + l.info.ID, l.thinking }
	o.ReadOnly = func() bool {
		m.mu.Lock()
		a := c.agent
		m.mu.Unlock()
		return a != nil && a.ReadOnly()
	}
	// Dynamically resolving unlisted tools would widen the lead's tool scope.
	o.Resolve = nil
	o.Inject = nil // leaves are foreground-only: no root notifications or questions
	nested := New(o)
	nested.slots, nested.owner, nested.parent = m.slots, c, m
	// Lead workers are foreground-only, so only expose Agent (no async parent tools).
	nested.tools = []core.Tool{agentTool{nested, nested.agentSpec()}}
	m.mu.Lock()
	if c.delegates != nil {
		nested.children = c.delegates.children // preserve owner-bound results across resume
	}
	c.delegates = nested
	m.mu.Unlock()
	return nested
}

func (m *Manager) inheritedFence(fallback *check.Fence) *check.Fence {
	if m.owner == nil {
		return fallback
	}
	m.parent.mu.Lock()
	a := m.owner.agent
	m.parent.mu.Unlock()
	if a != nil {
		if f := a.Fence(); f != nil {
			return f
		}
	}
	return fallback
}

// yieldParent releases one permit for the entire concurrent group, not one
// per tool call. All callers wait for its single reacquisition before returning.
func (m *Manager) yieldParent(ctx context.Context) func() {
	c, parent := m.owner, m.parent
	parent.mu.Lock()
	if c.ctx != nil {
		ctx = c.ctx // an individual tool timeout must not abandon the lead's permit
	}
	parent.mu.Unlock()
	c.yieldMu.Lock()
	if c.nestedWaits == 0 {
		c.yieldDone = make(chan struct{})
		parent.mu.Lock()
		c.release(m.slots)
		c.status = statusQueued
		parent.mu.Unlock()
	}
	c.nestedWaits++
	done := c.yieldDone
	c.yieldMu.Unlock()
	return func() {
		c.yieldMu.Lock()
		c.nestedWaits--
		if c.nestedWaits == 0 {
			// Holding yieldMu prevents a newly arriving call from releasing a permit
			// while this group is reacquiring it. No manager lock is held here.
			if m.slots.acquire(ctx) == nil {
				parent.mu.Lock()
				c.acquired()
				parent.mu.Unlock()
			}
			close(done)
		}
		c.yieldMu.Unlock()
		<-done
	}
}

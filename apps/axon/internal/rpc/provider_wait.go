package rpc

import "github.com/cheetahbyte/soma/pkg/client"

type providerWait struct {
	Type        string `json:"type"`
	OperationID string `json:"operation_id"`
	Waiting     bool   `json:"waiting"`
}

// A retry may open several streams in one operation. Report only the
// transitions into and out of a wait, never a count from an earlier run.
func (d *driver) watchProvider(op *operation) {
	waits := 0
	op.ctx = client.WithDrainWait(op.ctx, func(waiting bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.active != op {
			return
		}
		before := waits
		if waiting {
			waits++
		} else {
			waits--
		}
		if (before > 0) == (waits > 0) {
			return
		}
		for _, c := range d.clients {
			if c.kind == "tui" {
				d.sendToLocked(c, providerWait{"provider_wait", op.id, waits > 0})
			}
		}
	})
}

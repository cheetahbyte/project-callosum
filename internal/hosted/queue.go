package hosted

import (
	"context"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// startQueued performs a queued message as a run of this host, which clients
// can list, stream, steer and cancel like one they started. No client is
// needed. It returns when the run ended or was refused.
func (h *Host) startQueued(_ context.Context, m runtime.QueuedMessage) error {
	start := wire.StartRequest{RequestID: runtime.QueuedRequestPrefix + m.ID, Prompt: m.Message, ConversationID: m.ConversationID}
	ctx, cancel := runtime.RunContext(h.base, h.opts.DefaultTimeout)
	defer cancel()
	r, existing, ref := h.reserve(requestid.Key(ctx, start.RequestID), requestSum(start), "", cancel)
	if ref != nil || existing {
		return runtime.ErrQueueDeferred
	}
	defer h.wg.Done()
	defer h.endWork()
	panicked, err := h.perform(ctx, r, h.durable(r, start, agentTarget{queued: &m}), start.Prompt)
	if panicked {
		return errors.New("hosted: the queued run failed unexpectedly")
	}
	return err
}

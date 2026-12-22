package hosted

import (
	"context"
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var (
	refusedUnknown  = &refusal{status: http.StatusNotFound, code: wire.CodeUnknownRun, message: "no such run: it never existed, was evicted, or predates a host restart"}
	refusedNotOwner = &refusal{status: http.StatusConflict, code: wire.CodeNotOwner, message: "the run is live in another process; this host cannot stream or cancel it"}
	refusedHistory  = &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not read the run's work history"}

	refusedNotSteerable  = &refusal{status: http.StatusConflict, code: wire.CodeNotSteerable, message: "the run takes no steering: it ended, is finishing, or its process is gone; nothing was recorded"}
	refusedInMemorySteer = &refusal{status: http.StatusConflict, code: wire.CodeNotSteerable, message: "this host keeps no work history, so its runs take no steering; nothing was recorded"}
)

// refusedSteer is the answer to steering the runtime refused. Only safe
// text reaches a client; the message is never echoed.
func refusedSteer(err error) *refusal {
	switch {
	case errors.Is(err, runtime.ErrRunNotActive), errors.Is(err, runtime.ErrRunFinishing):
		return refusedNotSteerable
	case errors.Is(err, runtime.ErrRequestReused):
		return &refusal{status: http.StatusConflict, code: wire.CodeRequestConflict, message: "the request ID was already used for other work or steering; nothing was recorded"}
	case errors.Is(err, runtime.ErrSteeringInvalid):
		return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: "the steering must be non-empty text of at most 16 KiB; nothing was recorded"}
	case errors.Is(err, runtime.ErrRunNotFound), errors.Is(err, runtime.ErrNoWorkHistory):
		return refusedUnknown
	}
	return &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not record the steering"}
}

// find returns the run named id: one the host holds, or, on a durable
// host, one read from the work history (see saved).
func (h *Host) find(ctx context.Context, id string) (*run, *refusal) {
	if r := h.lookup(id); r != nil {
		return r, nil
	}
	if h.opts.Runtime == nil {
		return nil, refusedUnknown
	}
	return h.saved(ctx, id)
}

// saved reads run id from the work history into an ended run, or, while
// another process owns it, an active run marked not owned. Only top-level
// runs of the host's workspace and of assistants' main chats are served. A dead unfinished run is first
// recovered through the runtime, which records it as interrupted or
// stopped; it is never resumed. Nothing contacts a model.
func (h *Host) saved(ctx context.Context, id string) (*run, *refusal) {
	rt := h.opts.Runtime
	rec, err := rt.RunRecord(ctx, id)
	if err == nil && unfinished(rec) && !rec.Live {
		if err = rt.Recover(ctx, nil); err == nil {
			rec, err = rt.RunRecord(ctx, id)
		}
	}
	switch {
	case errors.Is(err, runtime.ErrRunNotFound), errors.Is(err, runtime.ErrRunAmbiguous), errors.Is(err, runtime.ErrNoWorkHistory):
		return nil, refusedUnknown
	case err != nil:
		return nil, refusedHistory
	case rec.RunID != id || rec.SideOf != "" || rec.DelegatedBy != "":
		return nil, refusedUnknown // a prefix, a side or delegated run
	}
	read := func() (runtime.ConversationView, error) { return rt.ReadConversation(ctx, rec.ConversationID) }
	if rec.Workspace != h.info.Workspace {
		// Main chats work in the assistant's own directory.
		assistant, ownerErr := rt.AssistantChatOwner(ctx, rec.ConversationID)
		switch {
		case ownerErr != nil:
			return nil, refusedHistory
		case assistant == "":
			return nil, refusedUnknown // another workspace's run
		}
		read = func() (runtime.ConversationView, error) { return rt.ReadAssistantChat(ctx, assistant) }
	}

	l := newEventLog(0, 0)
	l.runID, l.conversation, l.upstream, l.model, l.saved = rec.RunID, rec.ConversationID, rec.Upstream, rec.Model, true
	r := &run{cancel: func() {}, changed: make(chan struct{}), started: true}
	if unfinished(rec) {
		if !rec.Live {
			return nil, refusedHistory // its recovery failed: the record cannot be read
		}
		l.notOwned = true
		if rec.CancelAccepted {
			l.status = wire.StatusStopping
		}
		r.log = l
		return r, nil
	}

	view, err := read()
	if err != nil {
		return nil, refusedHistory
	}
	res := &wire.Result{Outcome: rec.Outcome}
	for _, t := range view.Turns {
		if t.RunID == id {
			l.text.WriteString(t.Answer)
			res.CommentaryEnds = t.CommentaryEnds
			break
		}
	}
	if rec.Outcome == "" {
		res.Outcome = rec.Recovery.Disposition
	}
	if !rec.FinishedAt.IsZero() {
		res.ElapsedMS = rec.FinishedAt.Sub(rec.StartedAt).Milliseconds()
	}
	l.result, l.status = res, wire.StatusEnded
	r.log = l
	return r, nil
}

// unfinished reports a run without a terminal record or recovery decision.
func unfinished(rec runtime.RunRecord) bool { return rec.Outcome == "" && rec.Recovery == nil }

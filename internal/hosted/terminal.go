package hosted

import (
	"context"
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type enqueueRequest struct {
	RequestID  string                `json:"request_id"`
	AfterRunID string                `json:"after_run_id"`
	Message    string                `json:"message"`
	Settings   runtime.QueueSettings `json:"settings"`
}

func (h *Host) terminalRoutes(mux *http.ServeMux) {
	read := func(call func(*http.Request) (any, error)) http.HandlerFunc {
		return h.terminal(func(w http.ResponseWriter, r *http.Request) {
			view, err := call(r)
			h.terminalReply(w, view, err)
		})
	}
	change := func(call func(context.Context, *http.Request) (any, error)) http.HandlerFunc {
		return h.terminal(func(w http.ResponseWriter, r *http.Request) { h.terminalChange(w, r, call) })
	}
	mux.HandleFunc("GET /v1/conversations/{id}/turns", h.terminal(h.handleTurns))
	mux.HandleFunc("GET /v1/conversations/{id}/context", read(func(r *http.Request) (any, error) {
		return h.opts.Runtime.ReadContext(r.Context(), r.PathValue("id"))
	}))
	mux.HandleFunc("GET /v1/conversations/{id}/handoff", read(func(r *http.Request) (any, error) {
		return h.opts.Runtime.ReadHandoffRecord(r.Context(), r.PathValue("id"))
	}))
	mux.HandleFunc("POST /v1/conversations/{id}/compact", h.terminal(h.transfer(func(ctx context.Context, id, instructions string) (any, error) {
		return h.opts.Runtime.CompactConversation(ctx, id, instructions)
	})))
	mux.HandleFunc("POST /v1/conversations/{id}/handoff", h.terminal(h.transfer(func(ctx context.Context, id, instructions string) (any, error) {
		return h.opts.Runtime.SummarizeHandoff(ctx, id, instructions)
	})))
	mux.HandleFunc("GET /v1/conversations/{id}/subagents", read(func(r *http.Request) (any, error) {
		items, err := h.opts.Runtime.ReadConversationSubagents(r.Context(), r.PathValue("id"))
		return struct {
			Version   int                    `json:"version"`
			Subagents []runtime.SubagentItem `json:"subagents"`
		}{runtime.ReadVersion, items}, err
	}))
	mux.HandleFunc("GET /v1/runs/{id}/operations/{operation}", read(func(r *http.Request) (any, error) {
		return h.opts.Runtime.ReadOperation(r.Context(), r.PathValue("id"), r.PathValue("operation"))
	}))
	mux.HandleFunc("POST /v1/subagents/{id}/stop", change(func(_ context.Context, r *http.Request) (any, error) {
		return struct{}{}, h.opts.Runtime.StopSubagent(r.PathValue("id"))
	}))
	mux.HandleFunc("GET /v1/conversations/{id}/queue", read(func(r *http.Request) (any, error) {
		rt, err := h.queueRuntime(r.Context(), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return rt.ReadQueue(r.Context(), r.PathValue("id"))
	}))
	mux.HandleFunc("POST /v1/conversations/{id}/queue", h.terminal(h.handleEnqueue))
	mux.HandleFunc("PUT /v1/conversations/{id}/queue/{message}", h.terminal(h.handleEditQueued))
	mux.HandleFunc("DELETE /v1/conversations/{id}/queue/{message}", change(func(ctx context.Context, r *http.Request) (any, error) {
		rt, err := h.queueRuntime(ctx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return rt.DiscardQueuedMessage(ctx, r.PathValue("id"), r.PathValue("message"))
	}))
	mux.HandleFunc("POST /v1/conversations/{id}/queue/{message}/release", change(func(ctx context.Context, r *http.Request) (any, error) {
		rt, err := h.queueRuntime(ctx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return rt.ReleaseQueue(ctx, r.PathValue("id"), r.PathValue("message"))
	}))
}

func (h *Host) transfer(call func(ctx context.Context, id, instructions string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Instructions string `json:"instructions"`
		}
		if msg := decodeBody(w, r, &input, "summary request"); msg != "" {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(h.base, cancel)()
		view, err := call(ctx, r.PathValue("id"), input.Instructions)
		h.terminalReply(w, view, err)
	}
}

func (h *Host) terminal(handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.opts.Runtime == nil {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "saved conversations need a durable host")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		handle(w, r)
	}
}

func (h *Host) queueRuntime(ctx context.Context, conversation string) (*runtime.Runtime, error) {
	placed, err := h.opts.Runtime.PlacedConversation(ctx, conversation)
	if errors.Is(err, runtime.ErrConversationNotFound) {
		return h.opts.Runtime, nil
	}
	return placed, err
}

func (h *Host) handleTurns(w http.ResponseWriter, r *http.Request) {
	before, limit, ok := pageOf(r.URL.Query(), "before")
	if !ok {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, badPage)
		return
	}
	view, err := h.opts.Runtime.ReadTurnsPage(r.Context(), r.PathValue("id"), before, limit)
	h.terminalReply(w, view, err)
}

func (h *Host) handleEnqueue(w http.ResponseWriter, r *http.Request) {
	var input enqueueRequest
	msg := decodeBody(w, r, &input, "queue request")
	switch {
	case msg != "":
	case !validRequestID(input.RequestID):
		msg = "request_id is required: at most 128 bytes of printable ASCII without spaces"
	case !validRequestID(input.AfterRunID):
		msg = "after_run_id must name the conversation's latest run"
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	h.terminalChange(w, r, func(ctx context.Context, r *http.Request) (any, error) {
		rt, err := h.queueRuntime(ctx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return rt.EnqueueMessage(ctx, runtime.EnqueueRequest{
			ConversationID: r.PathValue("id"), AfterRunID: input.AfterRunID, Message: input.Message, RequestID: input.RequestID, Settings: input.Settings,
		})
	})
}

func (h *Host) handleEditQueued(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Message string `json:"message"`
	}
	if msg := decodeBody(w, r, &input, "queue edit"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	h.terminalChange(w, r, func(ctx context.Context, r *http.Request) (any, error) {
		rt, err := h.queueRuntime(ctx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return rt.EditQueuedMessage(ctx, r.PathValue("id"), r.PathValue("message"), input.Message)
	})
}

func (h *Host) terminalChange(w http.ResponseWriter, r *http.Request, call func(context.Context, *http.Request) (any, error)) {
	var view any
	var err error
	if h.accept(w, r, func() { view, err = call(context.WithoutCancel(r.Context()), r) }) {
		h.terminalReply(w, view, err)
	}
}

func (h *Host) terminalReply(w http.ResponseWriter, view any, err error) {
	var invalid *inference.InputError
	var summary *inference.SummaryError
	switch {
	case err == nil:
		h.writeJSON(w, http.StatusOK, view)
	case errors.Is(err, runtime.ErrConversationNotFound):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
	case errors.Is(err, runtime.ErrRunNotFound), errors.Is(err, runtime.ErrOperationNotFound), errors.Is(err, runtime.ErrSubagentNotRunning):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownRun, err.Error())
	case errors.Is(err, runtime.ErrRequestReused):
		h.writeError(w, http.StatusConflict, wire.CodeRequestConflict, "the request ID was already used with different input")
	case errors.Is(err, runtime.ErrStaleRevision):
		h.writeError(w, http.StatusConflict, wire.CodeStaleRevision, "the conversation advanced; refresh before continuing; nothing was queued")
	case errors.Is(err, runtime.ErrQueuedMessageNotFound), errors.Is(err, runtime.ErrQueuedMessageStarted),
		errors.Is(err, runtime.ErrQueuedMessageDiscarded), errors.Is(err, runtime.ErrQueueNotHeld):
		h.writeError(w, http.StatusConflict, wire.CodeQueueUnavailable, err.Error())
	case errors.Is(err, runtime.ErrConversationInUse):
		h.writeError(w, http.StatusConflict, wire.CodeConversationBusy, err.Error())
	case errors.Is(err, runtime.ErrNothingToCompact):
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, err.Error())
	case errors.As(err, &summary):
		h.writeError(w, http.StatusBadGateway, wire.CodeInternal, summary.Message)
	case errors.As(err, &invalid):
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, invalid.Message)
	default:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not complete the request")
	}
}

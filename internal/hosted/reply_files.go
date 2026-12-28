package hosted

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// handleReplyFile sends one file of a turn the client can read in that
// thread. The client names a position, never a path.
func (h *Host) handleReplyFile(w http.ResponseWriter, req *http.Request) {
	index, err := strconv.Atoi(req.PathValue("index"))
	if err != nil {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "the reply file index must be a number")
		return
	}
	view, err := h.opts.Runtime.ReadAnyConversation(req.Context(), req.PathValue("id"))
	switch {
	case errors.Is(err, runtime.ErrConversationNotFound):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
		return
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the conversation")
		return
	}
	run := req.PathValue("run")
	if !slices.ContainsFunc(view.Turns, func(t runtime.TurnItem) bool {
		return t.RunID == run && index >= 0 && index < len(t.Outputs)
	}) {
		h.refuseReplyFile(w)
		return
	}
	data, err := h.opts.Runtime.ReadReplyFile(req.Context(), view.ID, run, index)
	switch {
	case errors.Is(err, runtime.ErrReplyFileNotFound):
		h.refuseReplyFile(w)
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the reply file")
	default:
		w.Header().Set("Content-Type", wire.ContentBytes)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		h.writeBytes(req.Context(), w, data)
	}
}

func (h *Host) refuseReplyFile(w http.ResponseWriter) {
	h.writeError(w, http.StatusNotFound, wire.CodeUnknownReplyFile, "the host has no intact reply file at that place of the conversation")
}

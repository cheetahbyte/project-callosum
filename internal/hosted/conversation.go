package hosted

import (
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (h *Host) handleConversation(w http.ResponseWriter, req *http.Request) {
	if h.opts.Runtime == nil {
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
		return
	}
	id, err := h.opts.Runtime.ConversationRevision(req.Context(), req.PathValue("id"))
	switch {
	case errors.Is(err, runtime.ErrConversationNotFound):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the conversation")
	default:
		r, ref := h.find(req.Context(), id)
		if ref != nil {
			h.writeError(w, ref.status, ref.code, ref.message)
			return
		}
		h.writeJSON(w, http.StatusOK, r.snapshot())
	}
}

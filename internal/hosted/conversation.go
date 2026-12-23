package hosted

import (
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (h *Host) handleConversation(w http.ResponseWriter, req *http.Request) {
	if h.opts.Runtime == nil {
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
		return
	}
	ctx, conversation := req.Context(), req.PathValue("id")
	rt := h.opts.Runtime
	id, err := rt.ConversationRevision(ctx, conversation)
	if _, isRemote := remote.PrincipalFrom(ctx); !isRemote && errors.Is(err, runtime.ErrConversationNotFound) {
		var placed *runtime.Runtime
		if placed, err = rt.PlacedConversation(ctx, conversation); err == nil {
			id, err = placed.ConversationRevision(ctx, conversation)
		}
	}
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
		h.writeJSON(w, http.StatusOK, r.snapshotFor(ctx))
	}
}

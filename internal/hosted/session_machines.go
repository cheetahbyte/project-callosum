package hosted

import (
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func (h *Host) handleSessionMachines(w http.ResponseWriter, req *http.Request) {
	if h.opts.Runtime == nil {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "machine selection needs a durable host")
		return
	}
	machines, err := h.opts.Runtime.SessionMachines(req.Context())
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not list its paired Computers")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.writeJSON(w, http.StatusOK, machines)
}

package hosted

import (
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// handleSkills lists the skills a main chat can use: the host user's only.
func (h *Host) handleSkills(w http.ResponseWriter, _ *http.Request) {
	h.writeJSON(w, http.StatusOK, h.opts.Runtime.ReadSkills(true))
}

// handleAssistantWork sends the transcript of project work the assistant's
// main chat started.
func (h *Host) handleAssistantWork(w http.ResponseWriter, req *http.Request) {
	view, err := h.opts.Runtime.ReadAssistantChatWork(req.Context(), req.PathValue("id"), req.PathValue("run"))
	switch {
	case errors.Is(err, runtime.ErrAssistantNotFound), errors.Is(err, runtime.ErrAssistantArchived):
		h.writeError(w, refusedAssistant.status, refusedAssistant.code, refusedAssistant.message)
	case errors.Is(err, runtime.ErrRunNotFound):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownRun, "that run is no project work of this assistant's chat")
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the project work")
	default:
		hidePaths(req, view)
		h.writeJSON(w, http.StatusOK, view)
	}
}

// hidePaths clears attachment paths for a paired client: a path of this
// machine could name another file on the client's.
func hidePaths(req *http.Request, view runtime.ConversationView) {
	if _, isRemote := remote.PrincipalFrom(req.Context()); !isRemote {
		return
	}
	for _, turn := range view.Turns {
		for i := range turn.Attachments {
			turn.Attachments[i].Path = ""
		}
	}
}

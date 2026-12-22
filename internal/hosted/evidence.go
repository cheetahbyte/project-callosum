package hosted

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (h *Host) handleScreenshots(w http.ResponseWriter, req *http.Request) {
	run := req.PathValue("run")
	if ref := h.ownsRun(req.Context(), req.PathValue("id"), run); ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	view, err := desktop.ListEvidence(h.opts.DataDir, run)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the run's screenshots")
		return
	}
	h.writeJSON(w, http.StatusOK, view)
}

func (h *Host) handleScreenshot(w http.ResponseWriter, req *http.Request) {
	run := req.PathValue("run")
	if ref := h.ownsRun(req.Context(), req.PathValue("id"), run); ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	data, err := desktop.ReadEvidence(h.opts.DataDir, run, req.PathValue("operation"))
	if err != nil {
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownScreenshot, "the host has no intact screenshot of that operation in that run")
		return
	}
	w.Header().Set("Content-Type", wire.ContentBytes)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	h.writeBytes(req.Context(), w, data)
}

// ownsRun refuses a run that is neither a turn of the assistant's main chat
// nor one of project work that chat started: the turns its clients can read.
func (h *Host) ownsRun(ctx context.Context, assistant, run string) *refusal {
	view, ref := h.readAssistantChat(ctx, assistant)
	if ref != nil {
		return ref
	}
	isRun := func(t runtime.TurnItem) bool { return t.RunID == run }
	if slices.ContainsFunc(view.Turns, isRun) {
		return nil
	}
	for _, t := range view.Turns {
		for _, p := range t.ProjectWork {
			if p.RunID == run {
				return nil
			}
			// The work may have been continued since.
			work, err := h.opts.Runtime.ReadAssistantChatWork(ctx, assistant, p.RunID)
			if err != nil {
				return &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not read the project work"}
			}
			if slices.ContainsFunc(work.Turns, isRun) {
				return nil
			}
		}
	}
	return &refusal{status: http.StatusNotFound, code: wire.CodeUnknownRun, message: "that run is not of this assistant's chat"}
}

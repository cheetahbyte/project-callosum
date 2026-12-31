package hosted

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (h *Host) handleThreads(w http.ResponseWriter, req *http.Request) {
	view, err := h.opts.Runtime.ReadProjectThreads(req.Context())
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not list its conversations")
		return
	}
	h.writeJSON(w, http.StatusOK, view)
}

func (h *Host) handleThread(w http.ResponseWriter, req *http.Request) {
	view, err := h.opts.Runtime.ReadAnyConversation(req.Context(), req.PathValue("id"))
	switch {
	case errors.Is(err, runtime.ErrConversationNotFound):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownConversation, "no such conversation")
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read the conversation")
	default:
		hidePaths(req, view)
		h.writeJSON(w, http.StatusOK, view)
	}
}

func (h *Host) handleQuestions(w http.ResponseWriter, req *http.Request) {
	view, err := h.opts.Runtime.ReadUserQuestions(req.Context())
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read its questions")
		return
	}
	h.writeJSON(w, http.StatusOK, view)
}

func (h *Host) handleAnswer(w http.ResponseWriter, req *http.Request) {
	var answer runtime.UserAnswer
	if msg := decodeBody(w, req, &answer, "answer"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	var err error
	if !h.accept(w, req, func() {
		err = h.opts.Runtime.AnswerUserQuestion(context.WithoutCancel(req.Context()), req.PathValue("id"), answer)
	}) {
		return
	}
	var invalid *inference.InputError
	switch {
	case errors.Is(err, runtime.ErrQuestionUnavailable):
		h.writeError(w, http.StatusConflict, wire.CodeQuestionUnavailable, "the question was answered elsewhere, or the work asking it ended")
	case errors.As(err, &invalid):
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, invalid.Message)
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not save the answer")
	default:
		h.writeJSON(w, http.StatusOK, struct{}{})
	}
}

func (h *Host) handleHistory(w http.ResponseWriter, req *http.Request) {
	if h.opts.Runtime == nil {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "saved conversations need a durable host")
		return
	}
	q := req.URL.Query()
	before, limit, ok := pageOf(q, "before")
	if !ok || !filepath.IsAbs(q.Get("workspace")) {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, badPage+", and an absolute workspace")
		return
	}
	view, err := h.opts.Runtime.ReadThreadsPage(req.Context(), q.Get("workspace"), before, limit)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not list its conversations")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.writeJSON(w, http.StatusOK, view)
}

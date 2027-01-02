package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

const (
	conversationPath = "/api/conversations/"
	threadPath       = "/api/threads/"
	readLimit        = 5 * time.Second
	sendLimit        = 55 * time.Second
)

func (a adapter) api(w http.ResponseWriter, r *http.Request) {
	if id, ok := eventsPath(r); ok {
		a.events(w, r, id)
		return
	}
	if r.Method == http.MethodPost {
		a.send(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readLimit)
	defer cancel()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/assistants":
		view, err := a.source.Assistants(ctx)
		if err != nil {
			upstreamError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/assistants/"):
		if id, ok := between(r.URL.Path, "/api/assistants/", "/chat"); ok {
			a.assistantChat(ctx, w, id)
		} else {
			problem(w, http.StatusNotFound, wire.CodeInvalidRequest, "No such API endpoint.")
		}
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, conversationPath):
		id := strings.TrimPrefix(r.URL.Path, conversationPath)
		if !fullID(id) {
			problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Enter a full conversation ID.")
			return
		}
		snap, err := a.source.Conversation(ctx, id)
		if err != nil {
			upstreamError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, snap)
	case r.Method == http.MethodGet && r.URL.Path == "/api/info":
		writeJSON(w, http.StatusOK, a.info)
	case r.Method == http.MethodGet && r.URL.Path == "/api/threads":
		view, err := a.source.ProjectThreads(ctx)
		if err != nil {
			upstreamError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, threadPath):
		a.thread(ctx, w, strings.TrimPrefix(r.URL.Path, threadPath))
	case r.Method == http.MethodGet && r.URL.Path == "/api/questions":
		view, err := a.source.Questions(ctx)
		if err != nil {
			upstreamError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case r.Method == http.MethodGet && r.URL.Path == "/api/models":
		catalog, err := a.source.Models(ctx)
		if err != nil {
			upstreamError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, catalog)
	default:
		problem(w, http.StatusNotFound, wire.CodeInvalidRequest, "No such API endpoint.")
	}
}

func (a adapter) thread(ctx context.Context, w http.ResponseWriter, id string) {
	if !fullID(id) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Enter a full conversation ID.")
		return
	}
	view, err := a.source.Thread(ctx, id)
	if err != nil {
		upstreamError(w, err, false)
		return
	}
	hideAttachmentPaths(view)
	writeJSON(w, http.StatusOK, view)
}

func fullID(id string) bool { return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == "" }

func validRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}

func upstreamError(w http.ResponseWriter, err error, dispatch bool) {
	switch {
	case errors.Is(err, errCheckoutMissing):
		problem(w, http.StatusConflict, "checkout_missing", "The project's folder no longer exists. Nothing was sent.")
	case errors.Is(err, errHostNotStarted):
		problem(w, http.StatusServiceUnavailable, "host_not_started", "Nothing was sent: "+err.Error())
	case client.IsCode(err, wire.CodeNotSteerable):
		problem(w, http.StatusConflict, wire.CodeNotSteerable, "The reply already finished. Nothing was sent.")
	case client.IsCode(err, wire.CodeNotResponsible):
		problem(w, http.StatusConflict, wire.CodeNotResponsible, "An assistant is responsible for this conversation. Nothing was sent.")
	case client.IsCode(err, wire.CodeQuestionUnavailable):
		problem(w, http.StatusConflict, wire.CodeQuestionUnavailable, "This question is no longer waiting for an answer.")
	case client.IsCode(err, wire.CodeInvalidConfiguration):
		problem(w, http.StatusBadRequest, wire.CodeInvalidConfiguration, "Nothing was sent: "+hostMessage(err))
	case client.IsCode(err, wire.CodeStaleRevision):
		problem(w, http.StatusConflict, wire.CodeStaleRevision, "The conversation advanced. Review its latest run before continuing.")
	case client.IsCode(err, wire.CodeConversationBusy), client.IsCode(err, wire.CodeBusy):
		problem(w, http.StatusConflict, wire.CodeConversationBusy, "Nothing was sent: "+hostMessage(err))
	case client.IsCode(err, wire.CodeRequestConflict):
		problem(w, http.StatusConflict, wire.CodeRequestConflict, "That request ID was already used. Nothing was started.")
	case client.IsCode(err, wire.CodeUnknownAssistant):
		problem(w, http.StatusNotFound, wire.CodeUnknownAssistant, "No such assistant.")
	case client.IsCode(err, wire.CodeUnknownConversation), client.IsCode(err, wire.CodeUnknownRun):
		problem(w, http.StatusNotFound, wire.CodeUnknownConversation, "No such conversation.")
	case client.IsCode(err, wire.CodeNotOwner):
		problem(w, http.StatusConflict, wire.CodeNotOwner, "Another process is running this work. It cannot be followed or changed here.")
	case dispatch && client.IsCode(err, wire.CodeInvalidRequest):
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Nothing was sent: "+hostMessage(err))
	case client.IsCode(err, wire.CodeInvalidRequest):
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "The host refused the request. Nothing was started.")
	case client.IsCode(err, wire.CodeShuttingDown), errors.Is(err, client.ErrUnavailable):
		problem(w, http.StatusServiceUnavailable, "unavailable", "The hosted runtime is unavailable.")
	case dispatch:
		problem(w, http.StatusBadGateway, "uncertain", "The host did not confirm dispatch. Review the conversation before sending again.")
	default:
		problem(w, http.StatusBadGateway, "observation_failed", "Could not read the conversation. Reopen it to try again.")
	}
}

func hostMessage(err error) string {
	if refusal, ok := errors.AsType[*client.Error](err); ok {
		message, _, _ := strings.Cut(refusal.Message, "; nothing was ")
		return message
	}
	return err.Error()
}

func problem(w http.ResponseWriter, status int, code wire.ErrorCode, message string) {
	writeJSON(w, status, wire.ErrorResponse{Error: wire.Error{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", wire.ContentJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

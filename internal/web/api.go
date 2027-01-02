package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

const (
	conversationPath = "/api/conversations/"
	threadPath       = "/api/threads/"
)

func (a adapter) api(w http.ResponseWriter, r *http.Request) {
	if id, ok := eventsPath(r); ok {
		a.events(w, r, id)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	switch {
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
	case r.Method == http.MethodPost && r.URL.Path == "/api/continue":
		a.continueConversation(ctx, w, r)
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
	for _, turn := range view.Turns {
		for i := range turn.Attachments {
			turn.Attachments[i].Path = ""
		}
	}
	writeJSON(w, http.StatusOK, view)
}

func (a adapter) continueConversation(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var body struct {
		ConversationID string `json:"conversation_id"`
		ExpectedRunID  string `json:"expected_run_id"`
		Prompt         string `json:"prompt"`
		RequestID      string `json:"request_id"`
	}
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != wire.ContentJSON {
		problem(w, http.StatusUnsupportedMediaType, wire.CodeInvalidRequest, "Send a JSON request.")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Invalid continuation request.")
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) || !fullID(body.ConversationID) || !fullID(body.ExpectedRunID) ||
		strings.TrimSpace(body.Prompt) == "" || !validRequestID(body.RequestID) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "A continuation needs a conversation ID, revision, request ID and message.")
		return
	}
	resp, err := a.source.Start(ctx, wire.StartRequest{
		ConversationID: body.ConversationID, ExpectedRunID: body.ExpectedRunID, Prompt: body.Prompt, RequestID: body.RequestID,
	})
	if err != nil {
		upstreamError(w, err, true)
		return
	}
	status := http.StatusCreated
	if resp.Duplicate {
		status = http.StatusOK
	}
	writeJSON(w, status, resp)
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
	case client.IsCode(err, wire.CodeStaleRevision):
		problem(w, http.StatusConflict, wire.CodeStaleRevision, "The conversation advanced. Review its latest run before continuing.")
	case client.IsCode(err, wire.CodeConversationBusy), client.IsCode(err, wire.CodeBusy):
		problem(w, http.StatusConflict, wire.CodeConversationBusy, "Work is still active. Nothing was started.")
	case client.IsCode(err, wire.CodeRequestConflict):
		problem(w, http.StatusConflict, wire.CodeRequestConflict, "That request ID was already used. Nothing was started.")
	case client.IsCode(err, wire.CodeUnknownConversation), client.IsCode(err, wire.CodeUnknownRun):
		problem(w, http.StatusNotFound, wire.CodeUnknownConversation, "No such conversation.")
	case client.IsCode(err, wire.CodeNotOwner):
		problem(w, http.StatusConflict, wire.CodeNotOwner, "Another process is running this work. It cannot be followed here.")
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

func problem(w http.ResponseWriter, status int, code wire.ErrorCode, message string) {
	writeJSON(w, status, wire.ErrorResponse{Error: wire.Error{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", wire.ContentJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

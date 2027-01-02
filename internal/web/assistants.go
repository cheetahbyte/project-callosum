package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (l local) Assistants(ctx context.Context) (runtime.AssistantsView, error) {
	return l.rt.ReadAssistants(ctx)
}

func (l local) AssistantChat(ctx context.Context, id string) (runtime.ConversationView, error) {
	view, err := l.rt.ReadAssistantChat(ctx, id)
	if errors.Is(err, runtime.ErrAssistantNotFound) || errors.Is(err, runtime.ErrAssistantArchived) {
		err = refused(http.StatusNotFound, wire.CodeUnknownAssistant, "no such assistant")
	}
	return view, err
}

func (l local) LocalChat(ctx context.Context, req wire.LocalChatRequest) (wire.StartResponse, error) {
	var resp wire.StartResponse
	view, err := l.AssistantChat(ctx, req.AssistantID)
	if err != nil {
		return resp, err
	}
	workspace := l.dataDir
	if len(view.Turns) > 0 {
		last := view.Turns[len(view.Turns)-1]
		for _, host := range client.LocalHosts(ctx, l.dataDir) {
			c, connectErr := l.connect(host.Workspace)
			if connectErr != nil {
				return resp, connectErr
			}
			snap, readErr := c.Snapshot(ctx, last.RunID)
			c.CloseIdleConnections()
			if readErr == nil && !snap.Saved && !snap.NotOwned {
				workspace = host.Workspace
				break
			}
		}
	}
	c, err := l.connect(workspace)
	if err != nil {
		return resp, err
	}
	defer c.CloseIdleConnections()
	if _, err = c.Host(ctx); errors.Is(err, client.ErrUnavailable) {
		err = l.start(ctx, workspace)
	}
	if err != nil {
		return resp, err
	}
	req.Workspace = workspace
	return c.LocalChat(ctx, req)
}

func (a adapter) assistantChat(ctx context.Context, w http.ResponseWriter, id string) {
	if !fullID(id) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Enter a full assistant ID.")
		return
	}
	view, err := a.source.AssistantChat(ctx, id)
	if err != nil {
		upstreamError(w, err, false)
		return
	}
	hideAttachmentPaths(view)
	writeJSON(w, http.StatusOK, view)
}

func (a adapter) sendAssistantChat(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		RequestID string `json:"request_id"`
		Prompt    string `json:"prompt"`
		Upstream  string `json:"upstream"`
		Model     string `json:"model"`
		Effort    string `json:"effort"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !fullID(id) || !validRequestID(body.RequestID) || len(body.RequestID) > runtime.MaxAgentRunID || strings.TrimSpace(body.Prompt) == "" {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "A message needs an assistant ID, request ID and text.")
		return
	}
	resp, err := a.source.LocalChat(ctx, wire.LocalChatRequest{
		AssistantID: id, RequestID: body.RequestID, Prompt: body.Prompt,
		Upstream: body.Upstream, Model: body.Model, Effort: body.Effort, Questions: true,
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

func hideAttachmentPaths(view runtime.ConversationView) {
	for _, turn := range view.Turns {
		for i := range turn.Attachments {
			turn.Attachments[i].Path = ""
		}
	}
}

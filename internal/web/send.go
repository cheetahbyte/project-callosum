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
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a adapter) send(w http.ResponseWriter, r *http.Request) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(sendLimit + readLimit)); err != nil {
		problem(w, http.StatusInternalServerError, wire.CodeInternal, "The request could not be handled. Nothing was sent.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sendLimit)
	defer cancel()
	switch r.URL.Path {
	case "/api/continue":
		a.continueConversation(ctx, w, r)
		return
	case "/api/start":
		a.startConversation(ctx, w, r)
		return
	case "/api/restart":
		a.restart(ctx, w)
		return
	}
	if id, ok := between(r.URL.Path, "/api/assistants/", "/chat"); ok {
		a.sendAssistantChat(ctx, w, r, id)
		return
	}
	if id, ok := between(r.URL.Path, "/api/runs/", "/steer"); ok {
		a.steer(ctx, w, r, id)
		return
	}
	if id, ok := between(r.URL.Path, "/api/runs/", "/cancel"); ok {
		a.cancel(ctx, w, r, id)
		return
	}
	if id, ok := between(r.URL.Path, "/api/questions/", "/answer"); ok {
		a.answer(ctx, w, r, id)
		return
	}
	problem(w, http.StatusNotFound, wire.CodeInvalidRequest, "No such API endpoint.")
}

func between(path, prefix, suffix string) (string, bool) {
	rest, ok := strings.CutPrefix(path, prefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(rest, suffix)
}

func (a adapter) restart(ctx context.Context, w http.ResponseWriter) {
	if r, ok := a.source.(interface{ Restart(context.Context) error }); ok {
		if err := r.Restart(ctx); err != nil {
			upstreamError(w, err, false)
			return
		}
	} else if a.info.DataDir != "" {
		for _, h := range client.LocalHosts(ctx, a.info.DataDir) {
			sock, err := client.SocketPath(a.info.DataDir, h.Workspace)
			if err != nil {
				continue
			}
			c := client.New(sock)
			err = c.Restart(ctx)
			c.CloseIdleConnections()
			if err != nil && !errors.Is(err, client.ErrUnavailable) {
				upstreamError(w, err, false)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"restarting": true})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if a.onRestart != nil {
		go a.onRestart()
	}
}

func (a adapter) continueConversation(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var body struct {
		ConversationID string   `json:"conversation_id"`
		ExpectedRunID  string   `json:"expected_run_id"`
		Prompt         string   `json:"prompt"`
		RequestID      string   `json:"request_id"`
		Upstream       string   `json:"upstream"`
		Model          string   `json:"model"`
		Effort         string   `json:"effort"`
		ReadOnly       bool     `json:"read_only"`
		Skills         []string `json:"skills"`
		Attachments    []string `json:"attachments"`
		MCPServers     []string `json:"mcp_servers"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !fullID(body.ConversationID) || !fullID(body.ExpectedRunID) || strings.TrimSpace(body.Prompt) == "" || !validRequestID(body.RequestID) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "A continuation needs a conversation ID, revision, request ID and message.")
		return
	}
	a.dispatch(ctx, w, wire.StartRequest{
		ConversationID: body.ConversationID, ExpectedRunID: body.ExpectedRunID, Prompt: body.Prompt, RequestID: body.RequestID,
		Upstream: body.Upstream, Model: body.Model, Effort: body.Effort,
		ReadOnly: body.ReadOnly, Skills: body.Skills, Attachments: body.Attachments, MCPServers: body.MCPServers,
		Retain: true, Background: !body.ReadOnly, Questions: true,
	})
}

func (a adapter) startConversation(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectID   string   `json:"project_id"`
		Prompt      string   `json:"prompt"`
		RequestID   string   `json:"request_id"`
		Worktree    bool     `json:"worktree"`
		Branch      string   `json:"branch"`
		Revision    string   `json:"revision"`
		Name        string   `json:"name"`
		Machine     string   `json:"machine"`
		Upstream    string   `json:"upstream"`
		Model       string   `json:"model"`
		Effort      string   `json:"effort"`
		ReadOnly    bool     `json:"read_only"`
		Skills      []string `json:"skills"`
		Attachments []string `json:"attachments"`
		MCPServers  []string `json:"mcp_servers"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.ProjectID == "" || strings.TrimSpace(body.Prompt) == "" || !validRequestID(body.RequestID) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "A new conversation needs a project ID, request ID and message.")
		return
	}
	view, err := a.source.ProjectThreads(ctx)
	if err != nil {
		problem(w, http.StatusBadGateway, "projects_unreadable", "The projects could not be read. Nothing was sent.")
		return
	}
	for _, item := range view.Threads {
		if item.ProjectID == body.ProjectID && item.ProjectPath != "" {
			a.dispatch(ctx, w, wire.StartRequest{
				Workspace: item.ProjectPath, Prompt: body.Prompt, RequestID: body.RequestID,
				Worktree: body.Worktree, Branch: body.Branch, Revision: body.Revision, Name: body.Name, Machine: body.Machine,
				Upstream: body.Upstream, Model: body.Model, Effort: body.Effort,
				ReadOnly: body.ReadOnly, Skills: body.Skills, Attachments: body.Attachments, MCPServers: body.MCPServers,
				Retain: true, Background: !body.ReadOnly && body.Machine == "", Questions: true,
			})
			return
		}
	}
	problem(w, http.StatusNotFound, "unknown_project", "No such project. Nothing was sent.")
}

func (a adapter) dispatch(ctx context.Context, w http.ResponseWriter, req wire.StartRequest) {
	resp, err := a.source.Start(ctx, req)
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

func (a adapter) steer(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) {
	var body wire.SteerRequest
	if !decode(w, r, &body) {
		return
	}
	if !fullID(id) || strings.TrimSpace(body.Message) == "" || !validRequestID(body.RequestID) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Steering needs a run ID, request ID and message.")
		return
	}
	resp, err := a.source.Steer(ctx, id, body)
	if err != nil {
		upstreamError(w, err, true)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a adapter) cancel(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) {
	var body struct{}
	if !decode(w, r, &body) {
		return
	}
	if !fullID(id) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Enter a full run ID.")
		return
	}
	snap, err := a.source.Cancel(ctx, id)
	if err != nil {
		upstreamError(w, err, true)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (a adapter) answer(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) {
	var body runtime.UserAnswer
	if !decode(w, r, &body) {
		return
	}
	if !fullID(id) {
		problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Enter a full question ID.")
		return
	}
	if err := a.source.Answer(ctx, id, body); err != nil {
		upstreamError(w, err, true)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func decode(w http.ResponseWriter, r *http.Request, body any) bool {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != wire.ContentJSON {
		problem(w, http.StatusUnsupportedMediaType, wire.CodeInvalidRequest, "Send a JSON request.")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	err := dec.Decode(body)
	if err == nil {
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			return true
		}
	}
	problem(w, http.StatusBadRequest, wire.CodeInvalidRequest, "Invalid request. Nothing was sent.")
	return false
}

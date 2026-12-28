package hosted

import (
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// This route is registered on the Unix socket only. In particular it can
// name local attachments and ask questions answered via the local store.
func (h *Host) handleLocalChat(w http.ResponseWriter, r *http.Request) {
	var in wire.LocalChatRequest
	msg := decodeBody(w, r, &in, "local chat request")
	start := wire.StartRequest{RequestID: in.RequestID, Prompt: in.Prompt, Skill: in.Skill, Attachments: in.Attachments, Upstream: in.Upstream, Model: in.Model, Effort: in.Effort, TimeoutMS: in.TimeoutMS, Workspace: in.Workspace}
	if msg == "" {
		msg = h.validateStart(start)
	}
	if msg == "" && (h.opts.Runtime == nil || in.AssistantID == "" || len(in.RequestID) > runtime.MaxAgentRunID) {
		msg = "a local chat needs a durable host, assistant ID and valid request ID"
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	h.start(w, r, start, agentTarget{localChat: true, assistant: in.AssistantID, project: in.ProjectID, projectChat: in.ProjectID != "", questions: in.Questions})
}

func (h *Host) handleCommands(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	commands := h.commands[r.PathValue("run")]
	h.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	h.writeJSON(w, http.StatusOK, commands)
}

func (h *Host) withCommands(observe func(runtime.Event)) (func(runtime.Event), func()) {
	owned := map[string]bool{}
	cleanup := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for id := range owned {
			delete(h.commands, id)
		}
	}
	return func(e runtime.Event) {
		if e.Kind == runtime.EventProgress && e.ParentRunID == "" && e.Progress.Activity != nil {
			if op := e.Progress.Activity.Operation; op != nil && op.Command != "" && (op.Name == "shell" || op.Name == "computer_shell") {
				h.mu.Lock()
				if h.commands == nil {
					h.commands = make(map[string][]wire.CommandPreview)
				}
				owned[e.RunID] = true
				h.commands[e.RunID] = wire.UpdateCommands(h.commands[e.RunID], op.OperationID, op.Command, op.PreviewTruncated, op.Phase == inference.ToolFinished)
				h.mu.Unlock()
			}
		}
		observe(e)
	}, cleanup
}

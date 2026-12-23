package hosted

import (
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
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
	h.start(w, r, start, agentTarget{assistant: in.AssistantID, project: in.ProjectID, projectChat: in.ProjectID != "", questions: in.Questions})
}

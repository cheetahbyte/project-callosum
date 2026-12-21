package runtime

import (
	"context"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ProjectAgentChatRequestPrefix namespaces the request IDs of dedicated chats.
const ProjectAgentChatRequestPrefix = "project-chat:"

// ProjectAgentChatsView lists current memberships and their dedicated chats.
type ProjectAgentChatsView struct {
	Version int                    `json:"version"`
	Agents  []ProjectAgentChatItem `json:"agents"`
}

// ProjectAgentChatItem identifies a permanent chat independently of UI selection.
type ProjectAgentChatItem struct {
	ProjectID      string `json:"project_id"`
	ProjectName    string `json:"project_name"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	Workspace      string `json:"workspace"`
	ConversationID string `json:"conversation_id,omitempty"`
}

// ReadProjectAgentChats lists all active project agents in this store.
func (rt *Runtime) ReadProjectAgentChats(ctx context.Context) (ProjectAgentChatsView, error) {
	v := ProjectAgentChatsView{Version: ReadVersion, Agents: []ProjectAgentChatItem{}}
	s, err := rt.openStore(ctx)
	if err != nil {
		return v, err
	}
	defer func() { _ = s.Close() }()
	rows, err := s.ProjectChats(ctx)
	for _, r := range rows {
		v.Agents = append(v.Agents, ProjectAgentChatItem(r))
	}
	return v, err
}

// ProjectAgentChat sends a message to this project agent's dedicated chat.
// First acceptance creates the conversation; subsequent turns preserve it.
func (rt *Runtime) ProjectAgentChat(ctx context.Context, projectID, assistantID, message string, opt AgentRunOptions) (AgentRun, inference.Result, error) {
	id, err := agentRunID(opt.ID, message)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	requestID := ProjectAgentChatRequestPrefix + id
	return rt.agentRun(ctx, opt, true, func(s *history.Store, workspace string) (history.AgentBrief, Request, error) {
		b, err := s.BeginProjectChat(ctx, workspace, projectID, assistantID, requestID)
		if err != nil {
			return b, Request{}, err
		}
		var prompt strings.Builder
		agentIntro(&prompt, b)
		prompt.WriteString("This is your dedicated project chat with the user, separate from individual work conversations. Do not claim to have started or taken over a work conversation unless the user used the explicit work controls.\n\nUser message:\n")
		prompt.WriteString(message)
		req := Request{Prompt: prompt.String(), Model: opt.Model, RequestID: requestID, Conversation: b.Work.ConversationID, NextTurn: b.Work.ConversationID != "", ExpectedRunID: opt.ExpectedRunID}
		if req.NextTurn {
			req.projectTurnWorkID = b.Work.ID
		} else {
			req.projectChatWorkID = b.Work.ID
		}
		return b, req, nil
	})
}

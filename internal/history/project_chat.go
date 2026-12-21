package history

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrProjectChatHome requires a chat turn to use the project's original checkout.
var ErrProjectChatHome = errors.New("open the project agent chat in its home checkout")

// ErrProjectChatBound means this chat already has its own conversation.
var ErrProjectChatBound = errors.New("the project agent chat is already established; reopen it and retry")

// ErrProjectChatTakeover protects the permanent identity of a project agent chat.
var ErrProjectChatTakeover = errors.New("a project agent chat cannot be taken over")

// ErrProjectSessionAlreadyReported means a session reply turn was already accepted.
var ErrProjectSessionAlreadyReported = errors.New("the project session already has a reply turn")

// ProjectChat identifies one agent's permanent chat for a project.
type ProjectChat struct {
	ProjectID, ProjectName, ID, Name, Workspace, ConversationID string
}

// ProjectChats lists active membership across projects without opening any chat.
func (s *Store) ProjectChats(ctx context.Context) ([]ProjectChat, error) {
	rows, err := s.q.ListProjectAgentChats(ctx)
	if err != nil {
		return nil, storageError("read project agent chats", err)
	}
	out := make([]ProjectChat, len(rows))
	for i, row := range rows {
		out[i] = ProjectChat{ProjectID: row.ProjectID, ProjectName: row.ProjectName, ID: row.ID, Name: row.Name, Workspace: row.Workspace, ConversationID: row.ConversationID.String}
	}
	return out, nil
}

// BeginProjectChat prepares a turn without binding a conversation until runtime admission.
func (s *Store) BeginProjectChat(ctx context.Context, workspace, projectID, assistantID, requestID string) (AgentBrief, error) {
	var b AgentBrief
	err := s.writeTx(ctx, "prepare project chat", func(q *sqldb.Queries, now int64) (err error) {
		b, err = s.agentBrief(ctx, q, workspace, projectID, assistantID)
		if err != nil {
			return err
		}
		home, err := q.ProjectChatHome(ctx, projectID)
		if err != nil {
			return err
		}
		if home != workspace {
			return refuse(ErrProjectChatHome)
		}
		w, err := getOrCreateProjectChat(ctx, q, s.newID(), workspace, projectID, assistantID, now)
		if err != nil {
			return err
		}
		b.Work = agentWorkOf(w)
		b.Run, b.Recorded, err = recordAgentRun(ctx, q, b.Work, requestID, now)
		return err
	})
	return b, err
}

func getOrCreateProjectChat(ctx context.Context, q *sqldb.Queries, id, workspace, projectID, assistantID string, now int64) (sqldb.ProjectWork, error) {
	w, err := q.ProjectChatWork(ctx, sqldb.ProjectChatWorkParams{ProjectID: projectID, AssistantID: assistantID})
	if !errors.Is(err, sql.ErrNoRows) {
		return w, err
	}
	w = sqldb.ProjectWork{ID: id, ProjectID: projectID, AssistantID: assistantID, Workspace: workspace, Kind: WorkAssignment, CreatedAt: now}
	if err := q.InsertProjectWork(ctx, sqldb.InsertProjectWorkParams{ID: w.ID, ProjectID: projectID, AssistantID: assistantID, Workspace: workspace, Kind: w.Kind, CreatedAt: now}); err != nil {
		return w, err
	}
	return w, q.InsertProjectChat(ctx, sqldb.InsertProjectChatParams{ProjectID: projectID, AssistantID: assistantID, WorkID: id})
}

func bindProjectChat(ctx context.Context, q *sqldb.Queries, workID, conversation string) error {
	if workID == "" {
		return nil
	}
	rows, err := q.GetProjectWork(ctx, workID)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].ConversationID.Valid {
		return refuse(ErrProjectChatBound)
	}
	w := rows[0]
	if _, err := activeAgent(ctx, q, w.ProjectID, w.AssistantID); err != nil {
		return err
	}
	return q.LinkProjectWork(ctx, sqldb.LinkProjectWorkParams{ID: workID, ConversationID: nullString(conversation)})
}

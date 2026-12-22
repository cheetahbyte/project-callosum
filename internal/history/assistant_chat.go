package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrAssistantChatTarget rejects stale or generic standalone chat continuations.
var ErrAssistantChatTarget = errors.New("open or refresh the assistant chat before continuing it")

// AssistantChatTarget looks up an active assistant's chat without starting one.
func (s *Store) AssistantChatTarget(ctx context.Context, assistantID string) (id, workspace string, err error) {
	if _, err = getActiveAssistant(ctx, s.q, assistantID); err != nil {
		if r, ok := errors.AsType[*refusal](err); ok {
			return "", "", r.err
		}
		return "", "", storageError("read assistant", err)
	}
	chat, err := s.q.GetAssistantChat(ctx, assistantID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", storageError("read assistant chat", err)
	}
	return chat.ID, chat.Workspace, nil
}

// AssistantChatOwner returns the assistant whose chat conversationID is, or
// "" when it is no assistant's chat.
func (s *Store) AssistantChatOwner(ctx context.Context, conversationID string) (string, error) {
	id, err := s.q.AssistantChatOwner(ctx, conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", storageError("read assistant chat", err)
	}
	return id, nil
}

// prepareAssistantChat validates and binds the chat in the same transaction
// that accepts the turn. Use current memory as context, not transcript text.
func (s *Store) prepareAssistantChat(ctx context.Context, q *sqldb.Queries, p *Pending, target, assistantID string) error {
	if assistantID == "" {
		if target == "" {
			return nil
		}
		_, err := q.AssistantChatOwner(ctx, target)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return err
		default:
			return refuse(ErrAssistantChatTarget)
		}
	}
	a, err := getActiveAssistant(ctx, q, assistantID)
	if err != nil {
		return err
	}
	chat, err := q.GetAssistantChat(ctx, assistantID)
	switch {
	case errors.Is(err, sql.ErrNoRows) && target == "":
		if err = q.InsertAssistantChat(ctx, sqldb.InsertAssistantChatParams{AssistantID: assistantID, ConversationID: p.ID}); err != nil {
			return err
		}
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	case target == "" || chat.ID != target:
		return refuse(ErrAssistantChatTarget)
	}
	memory, err := s.readMemory(a)
	if err != nil {
		return refuse(err)
	}
	var brief strings.Builder
	fmt.Fprintf(&brief, "You are %q (assistant ID %s), in your main chat with the user, outside any project checkout.\n\n", a.Name, a.ID)
	projects, err := q.ListAssistantProjects(ctx, assistantID)
	if err != nil {
		return err
	}
	if len(projects) > 0 {
		brief.WriteString("Your assigned projects (call start_work to request work in one; its outcome is reported back here):\n")
		for _, project := range projects {
			fmt.Fprintf(&brief, "- %q (project ID %s)\n", project.Name, project.ID)
		}
		brief.WriteString("\n")
	}
	brief.WriteString(MemoryContext(memory))
	brief.WriteString("User message:\n")
	p.assistantContext = brief.String()
	return nil
}

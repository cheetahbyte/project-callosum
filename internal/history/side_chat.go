package history

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrSideChatTools refuses an agent run in a side chat.
var ErrSideChatTools = errors.New("a side chat continues without tools")

type sideChatLink struct {
	run, conversation, agent string
}

// SideChatParent returns the run a side chat was opened during and that
// run's conversation. Both are empty for any other conversation. id may be a
// unique prefix.
func (s *Store) SideChatParent(ctx context.Context, workspace, id string) (run, conversation string, err error) {
	if id, err = s.resolve(ctx, workspace, id); err != nil {
		return "", "", err
	}
	link, err := readSideChat(ctx, s.q, id)
	if err != nil {
		return "", "", storageError("read side chat", err)
	}
	return link.run, link.conversation, nil
}

// SideChatParents maps each side chat of workspace to the conversation it was
// opened beside.
func (s *Store) SideChatParents(ctx context.Context, workspace string) (map[string]string, error) {
	rows, err := s.q.SideChatParents(ctx, workspace)
	if err != nil {
		return nil, storageError("list side chats", err)
	}
	parents := make(map[string]string, len(rows))
	for _, r := range rows {
		parents[r.ConversationID] = r.ParentID
	}
	return parents, nil
}

// readSideChat reads the link from the conversation's first run, which never
// changes, so side chats continued by earlier versions keep it.
func readSideChat(ctx context.Context, q *sqldb.Queries, id string) (sideChatLink, error) {
	runs, err := q.ConversationRunRequests(ctx, id)
	if err != nil || len(runs) == 0 {
		return sideChatLink{}, err
	}
	first, err := q.GetRunRecord(ctx, runs[0].ID)
	if errors.Is(err, sql.ErrNoRows) {
		return sideChatLink{}, nil
	}
	if err != nil || first.SideKind.String != SideFollowUp {
		return sideChatLink{}, err
	}
	parent, err := q.SideTarget(ctx, first.SideOfRunID.String)
	if err != nil {
		return sideChatLink{}, err
	}
	return sideChatLink{run: first.SideOfRunID.String, conversation: parent.ConversationID, agent: first.AgentID}, nil
}

// continueSideChat links a later turn to the run its side chat was opened
// during. The turn keeps the first turn's snapshot and records none.
func (p *Pending) continueSideChat(ctx context.Context, q *sqldb.Queries) error {
	link, err := readSideChat(ctx, q, p.ID)
	if err != nil || link.run == "" {
		return err
	}
	if p.Tools {
		return refuse(ErrSideChatTools)
	}
	p.SideOf, p.SideKind, p.sideConv, p.sideAgent = link.run, SideFollowUp, link.conversation, link.agent
	return nil
}

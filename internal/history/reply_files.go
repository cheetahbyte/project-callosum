package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrNoReplyFile reports that a run of a conversation has no reply file at a
// position.
var ErrNoReplyFile = errors.New("no such reply file")

func storedReplyFile(r sqldb.RunReplyFile) attachment.File {
	return attachment.File{SHA256: r.Sha256, Name: r.Name, MIME: r.Mime, Size: r.Size}
}

// SaveReplyFile stores item and appends it to the reply files of run, an
// unfinished agent run. A refused save stores nothing, and a cancelled one
// links nothing. Like RecordFeedback, a failure does not fail the store.
func (s *Store) SaveReplyFile(ctx context.Context, run string, item attachment.Item) error {
	const op = "save reply file"
	item, err := attachment.NewItem(item.Name, item.Data())
	if err != nil {
		return err
	}
	if err = s.poisoned(); err != nil {
		return err
	}
	// Checked before the content is written, and again with the link. The
	// write itself must not hold the database lock.
	if _, err = nextReplyFile(ctx, s.q, run, item.Name); err != nil {
		return err
	}
	if err = attachment.Save(s.root.Name(), []attachment.Item{item}); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(op, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := s.q.WithTx(tx)
	position, err := nextReplyFile(ctx, q, run, item.Name)
	if err != nil {
		return err
	}
	if err = q.InsertReplyFile(ctx, sqldb.InsertReplyFileParams{
		RunID: run, Position: position, Sha256: item.SHA256, Name: item.Name, Mime: item.MIME, Size: item.Size,
	}); err != nil {
		return storageError(op, err)
	}
	if err = tx.Commit(); err != nil {
		return storageError(op, err)
	}
	return nil
}

// nextReplyFile is the position of the next reply file of run, or why it
// takes none.
func nextReplyFile(ctx context.Context, q *sqldb.Queries, run, name string) (int64, error) {
	r, err := q.ReplyFileRun(ctx, run)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, fmt.Errorf("history: %w", ErrRunNotFound)
	case err != nil:
		return 0, storageError("read reply files", err)
	case !storedTools(r.Mode):
		return 0, fmt.Errorf("history: a text-only run attaches no files: %w", ErrInvalid)
	case r.Ended != 0:
		return 0, fmt.Errorf("history: %w", ErrNotActive)
	case r.Files >= attachment.MaxFiles:
		return 0, &attachment.Error{Name: name, Reason: fmt.Sprintf("a reply takes at most %d files", attachment.MaxFiles)}
	}
	return r.Files, nil
}

// ReplyFile returns the reply file of exactly run in exactly conversation at
// a zero-based position.
func (s *Store) ReplyFile(ctx context.Context, conversation, run string, index int) (attachment.File, error) {
	r, err := s.q.ReplyFile(ctx, sqldb.ReplyFileParams{ConversationID: conversation, RunID: run, Position: int64(index)})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return attachment.File{}, fmt.Errorf("history: %w", ErrNoReplyFile)
	case err != nil:
		return attachment.File{}, storageError("read reply file", err)
	}
	return storedReplyFile(r), nil
}

// conversationReplyFiles maps each run of a conversation to its reply files.
func conversationReplyFiles(ctx context.Context, q *sqldb.Queries, conversation string) (map[string][]attachment.File, error) {
	rows, err := q.ConversationReplyFiles(ctx, conversation)
	if err != nil {
		return nil, storageError("read reply files", err)
	}
	out := map[string][]attachment.File{}
	for _, r := range rows {
		out[r.RunID] = append(out[r.RunID], storedReplyFile(r))
	}
	return out, nil
}

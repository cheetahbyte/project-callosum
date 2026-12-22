package history

import (
	"context"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AttachmentPath is where the store's data directory holds f.
func (s *Store) AttachmentPath(f attachment.File) string { return f.Path(s.root.Name()) }

// ReadAttachment returns the content of f from the store's data directory.
func (s *Store) ReadAttachment(f attachment.File) ([]byte, error) {
	return attachment.ReadSaved(s.root.Name(), f)
}

func storedAttachment(r sqldb.RunAttachment) attachment.File {
	return attachment.File{SHA256: r.Sha256, Name: r.Name, MIME: r.Mime, Size: r.Size}
}

func insertAttachments(ctx context.Context, q *sqldb.Queries, run string, files []attachment.File) error {
	for i, f := range files {
		if err := q.InsertRunAttachment(ctx, sqldb.InsertRunAttachmentParams{
			RunID: run, Position: int64(i), Sha256: f.SHA256, Name: f.Name, Mime: f.MIME, Size: f.Size,
		}); err != nil {
			return err
		}
	}
	return nil
}

// sameAttachments reports whether run was sent with exactly files.
func sameAttachments(ctx context.Context, q *sqldb.Queries, run string, files []attachment.File) (bool, error) {
	rows, err := q.RunAttachments(ctx, run)
	if err != nil {
		return false, err
	}
	return slices.EqualFunc(rows, files, func(r sqldb.RunAttachment, f attachment.File) bool { return storedAttachment(r) == f }), nil
}

// conversationAttachments maps each run of a conversation to its files.
func conversationAttachments(ctx context.Context, q *sqldb.Queries, conversation string) (map[string][]attachment.File, error) {
	rows, err := q.ConversationAttachments(ctx, conversation)
	if err != nil {
		return nil, storageError("read attachments", err)
	}
	out := map[string][]attachment.File{}
	for _, r := range rows {
		out[r.RunID] = append(out[r.RunID], storedAttachment(r))
	}
	return out, nil
}

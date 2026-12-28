package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

// ErrReplyFileNotFound reports that a run of a conversation has no reply file
// at a position, or no longer has it as it was saved.
var ErrReplyFileNotFound = errors.New("no such saved reply file")

// ReadReplyFile returns the content of a file a run attached to its reply, by
// the exact conversation and run IDs and the zero-based position in
// TurnItem.Outputs. A missing or changed file is ErrReplyFileNotFound. It
// reads conversations of every workspace, so a caller that serves others must
// authorize the conversation first.
func (rt *Runtime) ReadReplyFile(ctx context.Context, conversationID, runID string, index int) ([]byte, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	file, err := store.ReplyFile(ctx, conversationID, runID, index)
	if errors.Is(err, history.ErrNoReplyFile) {
		return nil, ErrReplyFileNotFound
	}
	if err != nil {
		return nil, err
	}
	data, err := store.ReadAttachment(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrReplyFileNotFound, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// saveReplyFile stores item and links it to the reply of the unfinished agent
// run runID. A refused or cancelled save links nothing, and the run continues.
func (*Runtime) saveReplyFile(ctx context.Context, store *history.Store, runID string, item attachment.Item) error {
	return store.SaveReplyFile(ctx, runID, item)
}

// ReplyFiles never sends host paths. Input attachments retain their v1 path field.
type ReplyFiles []AttachmentItem

// MarshalJSON serializes only public metadata, including when a client re-encodes a turn.
func (files ReplyFiles) MarshalJSON() ([]byte, error) {
	type output struct {
		Name  string `json:"name"`
		MIME  string `json:"mime"`
		Size  int64  `json:"size"`
		Image bool   `json:"image"`
	}
	items := make([]output, len(files))
	for i, f := range files {
		items[i] = output{f.Name, f.MIME, f.Size, f.Image}
	}
	return json.Marshal(items)
}

func replyFiles(files []attachment.File) ReplyFiles {
	var out []AttachmentItem
	for _, f := range files {
		out = append(out, AttachmentItem{Name: f.Name, MIME: f.MIME, Size: f.Size, Image: f.Displayable()})
	}
	return out
}

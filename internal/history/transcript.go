package history

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
)

// TranscriptTurn is the visible part of a turn, not context for resuming it.
type TranscriptTurn struct {
	ProjectChat                    bool
	ProjectSessionReply            bool
	ProjectWorkID                  string
	CommentaryEnds                 []int
	ElapsedMS                      *int64
	Activity                       []string
	RunID, Prompt, Answer, Outcome string
	Steering                       []Steering
	Attachments                    []attachment.File
}

// Transcript resolves a conversation or unique prefix in workspace and reads
// its messages and steering in bulk. Unlike Show, it neither reconstructs nor
// validates tool exchanges and retained context for every run.
func (s *Store) Transcript(ctx context.Context, workspace, id string) (string, []TranscriptTurn, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return "", nil, err
	}
	rows, err := s.q.TranscriptTurns(ctx, id)
	if err != nil {
		return "", nil, storageError("read conversation", err)
	}
	ended := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.Format.Int64 > supportedFormat {
			return "", nil, newerFormat(r.ID, r.Format.Int64)
		}
		ended[r.ID] = r.Outcome.Valid || r.Disposition.Valid
	}
	steering, err := conversationSteering(ctx, s.q, id, ended)
	if err != nil {
		return "", nil, storageError("read steering", err)
	}
	files, err := conversationAttachments(ctx, s.q, id)
	if err != nil {
		return "", nil, err
	}
	out := make([]TranscriptTurn, len(rows))
	for i, r := range rows {
		out[i] = TranscriptTurn{
			ProjectChat: r.ProjectChat, ProjectWorkID: r.ProjectWorkID, ProjectSessionReply: r.ProjectSessionReply,
			RunID: r.ID, Prompt: r.Prompt, Answer: r.Answer.String,
			Outcome: turnOutcome(r.Outcome, r.Disposition), Steering: steering[r.ID], Attachments: files[r.ID],
		}
		t := &out[i]
		if t.ProjectSessionReply {
			t.Prompt = "" // runtime context, not a user message
		}
		if r.FinishedAt.Valid && r.FinishedAt.Int64 >= r.StartedAt {
			ms := time.Duration(r.FinishedAt.Int64 - r.StartedAt).Milliseconds()
			t.ElapsedMS = &ms
		}
		if r.CommentaryEnds.Valid && json.Unmarshal([]byte(r.CommentaryEnds.String), &t.CommentaryEnds) != nil {
			t.CommentaryEnds = nil // presentation metadata must never block continuation
		}
		// Some older runs retained the exact terminal reply. Split only if
		// that non-empty reply matches the answer suffix (checked by SQL).
		if !r.CommentaryEnds.Valid && r.LegacyFinalBytes > 0 && r.LegacyFinalBytes < int64(len(t.Answer)) {
			t.CommentaryEnds = []int{len(t.Answer) - int(r.LegacyFinalBytes)}
		}
		if json.Unmarshal([]byte(r.Activity), &t.Activity) != nil {
			t.Activity = nil
		}
	}
	return id, out, nil
}

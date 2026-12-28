package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// TranscriptTurn is the visible part of a turn, not context for resuming it.
type TranscriptTurn struct {
	ProjectChat                    bool
	ProjectSessionReply            bool
	ProjectWorkID                  string
	StartedAt                      time.Time
	CommentaryEnds                 []int
	ElapsedMS                      *int64
	Activity                       []string
	ActivitySummary                []ToolActivity
	RunID, Prompt, Answer, Outcome string
	Failure                        string
	Steering                       []Steering
	Attachments                    []attachment.File
	Outputs                        []attachment.File // attached to the reply by the run
	// ChangedPaths names up to TranscriptPaths files the turn wrote, sorted.
	ChangedPaths []string
}

// TranscriptPaths bounds the changed paths named by a TranscriptTurn.
const TranscriptPaths = 100

// ToolActivity counts the operations of a turn with one tool and action.
// Those neither failed nor unknown succeeded; none is both. Action is empty
// except for desktop operations recorded since schema version 32.
type ToolActivity struct {
	Tool, Action           string
	Count, Failed, Unknown int
}

// conversationActivity maps each run of a conversation to its operation
// counts, in order of first use.
func conversationActivity(ctx context.Context, q *sqldb.Queries, conversation string) (map[string][]ToolActivity, error) {
	rows, err := q.ConversationActivity(ctx, conversation)
	if err != nil {
		return nil, storageError("read activity", err)
	}
	out := map[string][]ToolActivity{}
	for _, r := range rows {
		out[r.RunID] = append(out[r.RunID], ToolActivity{
			Tool: r.Tool, Action: r.Action.String, Count: int(r.Operations), Failed: int(r.Failed), Unknown: int(r.Unknown),
		})
	}
	return out, nil
}

// changedPaths reads the files a run wrote, if its activity has any writes.
func (s *Store) changedPaths(ctx context.Context, run string, activity []ToolActivity) ([]string, error) {
	if !slices.ContainsFunc(activity, func(a ToolActivity) bool { return a.Tool == "write" || a.Tool == "edit" }) {
		return nil, nil
	}
	paths, err := s.q.RunChangedPaths(ctx, sqldb.RunChangedPathsParams{RunID: run, Limit: TranscriptPaths})
	if err != nil {
		return nil, storageError("read changed paths", err)
	}
	return paths, nil
}

func commentaryEnds(saved sql.NullString, legacyFinal int64, answer int) []int {
	if saved.Valid {
		var ends []int
		if json.Unmarshal([]byte(saved.String), &ends) != nil {
			return nil // presentation metadata must never block continuation
		}
		return ends
	}
	// Some older runs retained the exact terminal reply. Split only if that
	// non-empty reply matches the answer suffix (checked by SQL).
	if legacyFinal > 0 && legacyFinal < int64(answer) {
		return []int{answer - int(legacyFinal)}
	}
	return nil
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
	outputs, err := conversationReplyFiles(ctx, s.q, id)
	if err != nil {
		return "", nil, err
	}
	activity, err := conversationActivity(ctx, s.q, id)
	if err != nil {
		return "", nil, err
	}
	out := make([]TranscriptTurn, len(rows))
	for i, r := range rows {
		out[i] = TranscriptTurn{
			ProjectChat: r.ProjectChat, ProjectWorkID: r.ProjectWorkID, ProjectSessionReply: r.ProjectSessionReply,
			RunID: r.ID, Prompt: r.Prompt, Answer: r.Answer.String,
			Outcome: turnOutcome(r.Outcome, r.Disposition), Steering: steering[r.ID], Attachments: files[r.ID], Outputs: outputs[r.ID],
			ActivitySummary: activity[r.ID], StartedAt: time.Unix(0, r.StartedAt), Failure: r.Failure,
		}
		t := &out[i]
		if t.ChangedPaths, err = s.changedPaths(ctx, r.ID, t.ActivitySummary); err != nil {
			return "", nil, err
		}
		if t.ProjectSessionReply {
			t.Prompt = "" // runtime context, not a user message
		}
		if r.FinishedAt.Valid && r.FinishedAt.Int64 >= r.StartedAt {
			ms := time.Duration(r.FinishedAt.Int64 - r.StartedAt).Milliseconds()
			t.ElapsedMS = &ms
		}
		t.CommentaryEnds = commentaryEnds(r.CommentaryEnds, r.LegacyFinalBytes, len(t.Answer))
		if json.Unmarshal([]byte(r.Activity), &t.Activity) != nil {
			t.Activity = nil
		}
	}
	return id, out, nil
}

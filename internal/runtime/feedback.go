package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

var errFeedbackNotRecorded = errors.New("not recorded: the feedback journal could not be written; continue your work")

// FeedbackView lists the feedback journal, newest first.
type FeedbackView struct {
	Version int            `json:"version"`
	Entries []FeedbackItem `json:"entries"`
}

// FeedbackItem is one report with the session it came from. RootRunID and
// ParentConversationID are set only for a delegated run.
type FeedbackItem struct {
	ID                   string    `json:"id"`
	RecordedAt           time.Time `json:"recorded_at"`
	Kind                 string    `json:"kind"`
	Problem              string    `json:"problem"`
	Workaround           string    `json:"workaround,omitempty"`
	Suggestion           string    `json:"suggestion,omitempty"`
	Workspace            string    `json:"workspace"`
	ConversationID       string    `json:"conversation_id"`
	RunID                string    `json:"run_id"`
	RootRunID            string    `json:"root_run_id,omitempty"`
	ParentConversationID string    `json:"parent_conversation_id,omitempty"`
	AssistantID          string    `json:"assistant_id,omitempty"`
	Assistant            string    `json:"assistant,omitempty"`
	SessionAvailable     bool      `json:"session_available"`
}

// ReadFeedback reads the journal of this data directory. An empty workspace
// selects every entry; otherwise it is an absolute path, which may no longer
// exist.
func (rt *Runtime) ReadFeedback(ctx context.Context, workspace string) (FeedbackView, error) {
	if workspace != "" {
		if !filepath.IsAbs(workspace) {
			return FeedbackView{}, &inference.InputError{Field: "workspace", Message: "the workspace must be an absolute path"}
		}
		workspace = filepath.Clean(workspace)
		if resolved, err := filepath.EvalSymlinks(workspace); err == nil {
			workspace = resolved
		}
	}
	s, err := rt.openStore(ctx)
	if err != nil {
		return FeedbackView{}, err
	}
	defer func() { _ = s.Close() }()
	entries, err := s.ListFeedback(ctx, workspace)
	if err != nil {
		return FeedbackView{}, err
	}
	view := FeedbackView{Version: ReadVersion, Entries: make([]FeedbackItem, len(entries))}
	for i, f := range entries {
		view.Entries[i] = FeedbackItem{
			ID: f.ID, RecordedAt: f.RecordedAt.UTC(), Kind: f.Kind, Problem: f.Problem, Workaround: f.Workaround, Suggestion: f.Suggestion,
			Workspace: f.Workspace, ConversationID: f.ConversationID, RunID: f.RunID,
			RootRunID: f.RootRunID, ParentConversationID: f.ParentConversationID,
			AssistantID: f.AssistantID, Assistant: f.Assistant, SessionAvailable: f.SessionAvailable,
		}
	}
	return view, nil
}

func (rt *Runtime) feedbackRecorder(s *history.Store, runID string) func(context.Context, inference.Feedback) error {
	return func(ctx context.Context, f inference.Feedback) error {
		rt.hit("before-feedback-commit")
		err := s.RecordFeedback(ctx, runID, history.FeedbackReport{Kind: f.Kind, Problem: f.Problem, Workaround: f.Workaround, Suggestion: f.Suggestion})
		if err != nil {
			return errFeedbackNotRecorded
		}
		rt.hit("after-feedback")
		return nil
	}
}

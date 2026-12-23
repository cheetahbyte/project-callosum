package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ErrQuestionUnavailable means the run ended or another client answered.
var ErrQuestionUnavailable = history.ErrQuestionUnavailable

// UserQuestion belongs to a requesting run and is presented at its originating chat.
type UserQuestion struct {
	ID                   string           `json:"id"`
	ConversationID       string           `json:"conversation_id"`
	CodingConversationID string           `json:"coding_conversation_id,omitempty"`
	RunID                string           `json:"run_id"`
	Assistant            string           `json:"assistant"`
	Project              string           `json:"project,omitempty"`
	Question             string           `json:"question"`
	Options              []QuestionOption `json:"options"`
	Recommended          string           `json:"recommended,omitempty"`
	Reason               string           `json:"reason,omitempty"`
}

// QuestionOption is a selectable reply with an optional comparison preview.
type QuestionOption struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Preview string `json:"preview,omitempty"`
}

// UserAnswer contains either one exact option ID or custom text.
type UserAnswer struct {
	OptionID string `json:"option_id,omitempty"`
	Custom   string `json:"custom,omitempty"`
}

// UserQuestionsView lists the local store’s unanswered live questions.
type UserQuestionsView struct {
	Version   int            `json:"version"`
	Questions []UserQuestion `json:"questions"`
}

type questionRoute struct {
	enabled                    bool
	origin, assistant, project string
}

// ReadUserQuestions reads waiting questions without sending a model request.
func (rt *Runtime) ReadUserQuestions(ctx context.Context) (UserQuestionsView, error) {
	view := UserQuestionsView{Version: ReadVersion, Questions: []UserQuestion{}}
	s, err := rt.openStore(ctx)
	if err != nil {
		return view, err
	}
	defer func() { _ = s.Close() }()
	rows, err := s.WaitingUserQuestions(ctx)
	if err != nil {
		return view, err
	}
	for _, r := range rows {
		var q UserQuestion
		if err := json.Unmarshal([]byte(r.Payload), &q); err != nil {
			return view, fmt.Errorf("invalid stored question: %w", err)
		}
		q.ID = r.ID
		view.Questions = append(view.Questions, q)
	}
	return view, nil
}

// AnswerUserQuestion saves an exact reply for the original waiting call.
func (rt *Runtime) AnswerUserQuestion(ctx context.Context, id string, answer UserAnswer) error {
	answer.Custom = strings.TrimSpace(answer.Custom)
	if (answer.OptionID == "") == (answer.Custom == "") || len(answer.Custom) > 4000 {
		return &inference.InputError{Field: "answer", Message: "provide one option ID or up to 4000 bytes of custom text"}
	}
	s, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	return s.AnswerUserQuestion(ctx, id, func(payload string) (string, error) {
		if answer.OptionID != "" {
			var q UserQuestion
			if err := json.Unmarshal([]byte(payload), &q); err != nil {
				return "", fmt.Errorf("invalid stored question: %w", err)
			}
			if !slices.ContainsFunc(q.Options, func(o QuestionOption) bool { return o.ID == answer.OptionID }) {
				return "", &inference.InputError{Field: "answer", Message: "that is not an option for this question"}
			}
		}
		b, err := json.Marshal(answer)
		return string(b), err
	})
}

func (rt *Runtime) questionHandler(store *history.Store, pending *history.Pending, route questionRoute) func(context.Context, json.RawMessage) (string, error) {
	if !route.enabled {
		return nil
	}
	return func(ctx context.Context, args json.RawMessage) (string, error) {
		return rt.askUser(ctx, store, pending, route, args)
	}
}

func (rt *Runtime) askUser(ctx context.Context, s *history.Store, pending *history.Pending, route questionRoute, args json.RawMessage) (string, error) {
	q, err := parseUserQuestion(args)
	if err != nil {
		return "", err
	}
	q.RunID, q.ConversationID, q.Assistant, q.Project = pending.RunID, route.origin, route.assistant, route.project
	if q.ConversationID == "" {
		q.ConversationID = pending.ID
	} else if q.ConversationID != pending.ID {
		q.CodingConversationID = pending.ID
	}
	payload, err := json.Marshal(q)
	if err != nil {
		return "", err
	}
	id, err := s.CreateUserQuestion(ctx, q.RunID, q.ConversationID, string(payload))
	if err != nil {
		return "", err
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// A cancelled read must not poison the store; settle the pending question
			// under the same bounded cleanup policy as finishing the run.
			cleanup, cancel := rt.bounded(ctx)
			defer cancel()
			if err := s.CloseUserQuestion(cleanup, id); err != nil {
				return "", err
			}
			return "", ctx.Err()
		case <-ticker.C:
			answer, err := s.UserQuestionAnswer(ctx, id)
			if err != nil || answer != "" {
				return answer, err
			}
		}
	}
}

func parseUserQuestion(args json.RawMessage) (UserQuestion, error) {
	var q UserQuestion
	// Decode only the model's fields, never its routing metadata.
	var input struct {
		Question    string           `json:"question"`
		Options     []QuestionOption `json:"options"`
		Recommended string           `json:"recommended"`
		Reason      string           `json:"reason"`
	}
	dec := json.NewDecoder(strings.NewReader(string(args)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return q, fmt.Errorf("invalid question: %w", err)
	}
	q.Question, q.Options, q.Recommended, q.Reason = strings.TrimSpace(input.Question), input.Options, input.Recommended, strings.TrimSpace(input.Reason)
	if q.Question == "" || len(q.Options) < 2 || len(q.Options) > 6 {
		return q, fmt.Errorf("provide a question and two to six options")
	}
	seen := map[string]bool{}
	for i := range q.Options {
		o := &q.Options[i]
		o.Label, o.Preview = strings.TrimSpace(o.Label), strings.TrimSpace(o.Preview)
		if !validName(o.ID) || len(o.ID) > 48 || o.Label == "" || len(o.Label) > 160 || len(o.Preview) > 1200 || seen[o.ID] {
			return q, fmt.Errorf("option IDs must be unique; use short labels and previews of at most 1200 bytes")
		}
		seen[o.ID] = true
	}
	if q.Recommended == "" && q.Reason != "" || q.Recommended != "" && (!seen[q.Recommended] || q.Reason == "") {
		return q, fmt.Errorf("a recommendation must name an option ID and explain why")
	}
	return q, nil
}

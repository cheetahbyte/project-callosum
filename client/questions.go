package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

const questionPoll = 100 * time.Millisecond

// ErrNoQuestion reports that a run ended without asking.
var ErrNoQuestion = errors.New("the run ended without a waiting question")

type (
	// Question is a decision a live run waits for.
	Question struct {
		ID string `json:"id"`
		// ConversationID is where to show the question: the conversation of
		// RunID, or the assistant chat that started its work.
		ConversationID string           `json:"conversation_id"`
		RunID          string           `json:"run_id"`
		Assistant      string           `json:"assistant"` // empty for an ordinary run
		Project        string           `json:"project,omitempty"`
		Text           string           `json:"question"`
		Options        []QuestionOption `json:"options"`
		Recommended    string           `json:"recommended,omitempty"` // an option ID
		Reason         string           `json:"reason,omitempty"`      // why it is recommended
	}
	// QuestionOption is one choice, with an optional plain-text preview.
	QuestionOption struct {
		ID      string `json:"id"`
		Label   string `json:"label"`
		Preview string `json:"preview,omitempty"`
	}
	// Answer is either the ID of an option or custom text of at most 4000
	// bytes.
	Answer struct {
		OptionID string `json:"option_id,omitempty"`
		Custom   string `json:"custom,omitempty"`
	}
)

// Questions lists the questions waiting in the host's data directory, also
// those of other workspaces and assistants. A run asks only when its
// StartRequest set Questions.
func (c *Client) Questions(ctx context.Context) ([]Question, error) {
	var view struct {
		Version   int        `json:"version"`
		Questions []Question `json:"questions"`
	}
	if err := c.t.Call(ctx, http.MethodGet, "/v1/questions", nil, &view); err != nil {
		return nil, err
	}
	return view.Questions, checkVersion(view.Version)
}

// AwaitQuestion returns the question a run waits with. Call it when a stream
// shows an EventTool of AskUserTool in phase "started": the question can appear
// a moment later. It returns ErrNoQuestion once the run ended, and otherwise
// waits until ctx ends, so cancel ctx when that operation finishes.
func (c *Client) AwaitQuestion(ctx context.Context, runID string) (Question, error) {
	tick := time.NewTicker(questionPoll)
	defer tick.Stop()
	for {
		questions, err := c.Questions(ctx)
		if err != nil {
			return Question{}, err
		}
		for _, q := range questions {
			if q.RunID == runID {
				return q, nil
			}
		}
		run, err := c.Run(ctx, runID)
		if err != nil {
			return Question{}, err
		}
		if run.Status == StatusEnded {
			return Question{}, ErrNoQuestion
		}
		select {
		case <-ctx.Done():
			return Question{}, ctx.Err()
		case <-tick.C:
		}
	}
}

// Answer replies to a waiting question, and the run continues with it. Of
// competing answers one is used; the others, and any after the run ended, are
// CodeQuestionUnavailable. It never retries: after an uncertain failure read
// Questions, where an answered question is gone.
func (c *Client) Answer(ctx context.Context, questionID string, answer Answer) error {
	if questionID == "" {
		return errors.New("empty question ID")
	}
	body, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return c.t.Call(ctx, http.MethodPost, "/v1/questions/"+url.PathEscape(questionID)+"/answer", body, &struct{}{})
}

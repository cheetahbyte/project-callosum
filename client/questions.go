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

var ErrNoQuestion = errors.New("the run ended without a waiting question")

type (
	Question struct {
		ID             string           `json:"id"`
		ConversationID string           `json:"conversation_id"`
		RunID          string           `json:"run_id"`
		Assistant      string           `json:"assistant"`
		Project        string           `json:"project,omitempty"`
		Text           string           `json:"question"`
		Options        []QuestionOption `json:"options"`
		Recommended    string           `json:"recommended,omitempty"`
		Reason         string           `json:"reason,omitempty"`
	}
	QuestionOption struct {
		ID      string `json:"id"`
		Label   string `json:"label"`
		Preview string `json:"preview,omitempty"`
	}
	Answer struct {
		OptionID string `json:"option_id,omitempty"`
		Custom   string `json:"custom,omitempty"`
	}
)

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

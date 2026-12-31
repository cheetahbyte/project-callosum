package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// ProjectThreads lists recent conversations of all projects of the runtime.
func (c *Client) ProjectThreads(ctx context.Context) (runtime.ProjectThreadsView, error) {
	var view runtime.ProjectThreadsView
	err := c.Call(ctx, http.MethodGet, "/v1/threads", nil, &view)
	return view, err
}

// Thread returns the saved transcript of a conversation in any checkout.
func (c *Client) Thread(ctx context.Context, id string) (runtime.ConversationView, error) {
	var view runtime.ConversationView
	if id == "" {
		return view, errors.New("empty conversation ID")
	}
	err := c.Call(ctx, http.MethodGet, "/v1/threads/"+url.PathEscape(id), nil, &view)
	return view, err
}

// Questions lists the questions waiting for the user.
func (c *Client) Questions(ctx context.Context) (runtime.UserQuestionsView, error) {
	var view runtime.UserQuestionsView
	err := c.Call(ctx, http.MethodGet, "/v1/questions", nil, &view)
	return view, err
}

// Answer replies to a waiting question. It never retries; a refusal with
// wire.CodeQuestionUnavailable means this answer was not used.
func (c *Client) Answer(ctx context.Context, id string, answer runtime.UserAnswer) error {
	if id == "" {
		return errors.New("empty question ID")
	}
	body, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return c.Call(ctx, http.MethodPost, "/v1/questions/"+url.PathEscape(id)+"/answer", body, &struct{}{})
}

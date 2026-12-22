package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// Assistants lists the active assistants of a durable host.
func (c *Client) Assistants(ctx context.Context) (runtime.AssistantsView, error) {
	var view runtime.AssistantsView
	err := c.call(ctx, http.MethodGet, "/v1/assistants", nil, &view)
	return view, err
}

// AssistantChat returns the saved transcript of an assistant's main chat.
func (c *Client) AssistantChat(ctx context.Context, assistantID string) (runtime.ConversationView, error) {
	var view runtime.ConversationView
	path, err := assistantPath(assistantID, "/chat")
	if err != nil {
		return view, err
	}
	err = c.call(ctx, http.MethodGet, path, nil, &view)
	return view, err
}

// SendAssistantChat starts a turn in an assistant's main chat. Like Start it
// never retries; resending the same request resolves uncertain acceptance.
// Follow the returned run.
func (c *Client) SendAssistantChat(ctx context.Context, assistantID string, req wire.AssistantChatRequest) (wire.StartResponse, error) {
	path, err := assistantPath(assistantID, "/chat")
	if err != nil {
		return wire.StartResponse{}, err
	}
	return c.start(ctx, path, req)
}

// StopAssistantChat cancels the current turn of an assistant's main chat
// and returns the turns it stopped: none when the chat was idle.
func (c *Client) StopAssistantChat(ctx context.Context, assistantID string) ([]wire.Snapshot, error) {
	path, err := assistantPath(assistantID, "/stop")
	if err != nil {
		return nil, err
	}
	var resp wire.RunsResponse
	err = c.call(ctx, http.MethodPost, path, nil, &resp)
	return resp.Runs, err
}

func assistantPath(id, suffix string) (string, error) {
	if id == "" {
		return "", errors.New("empty assistant ID")
	}
	return "/v1/assistants/" + url.PathEscape(id) + suffix, nil
}

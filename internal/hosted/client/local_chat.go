package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// LocalChat starts a durable chat through the local runtime.
func (c *Client) LocalChat(ctx context.Context, req wire.LocalChatRequest) (wire.StartResponse, error) {
	return c.Submit(ctx, "/v1/local-chats", req)
}

// LocalCommands reads transient shell previews over the private chat socket.
func (c *Client) LocalCommands(ctx context.Context, run string) ([]wire.CommandPreview, error) {
	var previews []wire.CommandPreview
	err := c.Call(ctx, http.MethodGet, "/v1/local-chats/"+url.PathEscape(run)+"/commands", nil, &previews)
	return previews, err
}

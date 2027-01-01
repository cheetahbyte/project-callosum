package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func (c *Client) LocalChat(ctx context.Context, req wire.LocalChatRequest) (wire.StartResponse, error) {
	return c.Submit(ctx, "/v1/local-chats", req)
}

func (c *Client) LocalCommands(ctx context.Context, run string) ([]wire.CommandPreview, error) {
	var previews []wire.CommandPreview
	err := c.Call(ctx, http.MethodGet, "/v1/local-chats/"+url.PathEscape(run)+"/commands", nil, &previews)
	return previews, err
}

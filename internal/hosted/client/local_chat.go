package client

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// LocalChat starts a durable chat through the local runtime.
func (c *Client) LocalChat(ctx context.Context, req wire.LocalChatRequest) (wire.StartResponse, error) {
	return c.start(ctx, "/v1/local-chats", req)
}

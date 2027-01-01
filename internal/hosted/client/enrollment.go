package client

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func (c *Client) InviteClient(ctx context.Context, name string) (wire.InvitationResponse, error) {
	var invitation wire.InvitationResponse
	err := c.changeClient(ctx, "/v1/clients/invite", name, &invitation)
	return invitation, err
}

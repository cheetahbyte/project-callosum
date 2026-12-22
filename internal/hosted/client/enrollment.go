package client

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// InviteClient creates a single-use invitation for a new client name on the
// serving host. Inviting the name again replaces the invitation.
func (c *Client) InviteClient(ctx context.Context, name string) (wire.InvitationResponse, error) {
	var invitation wire.InvitationResponse
	err := c.changeClient(ctx, "/v1/clients/invite", name, &invitation)
	return invitation, err
}

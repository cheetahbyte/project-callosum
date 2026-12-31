package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

var errLocalAdmin = errors.New("client administration requires the host's Unix socket")

// PairClient creates a credential and returns its one-time enrollment.
// This request is not retried. After an uncertain failure, list the clients
// and revoke a credential whose enrollment was lost.
func (c *Client) PairClient(ctx context.Context, name string) (remote.Enrollment, error) {
	var enrollment remote.Enrollment
	err := c.changeClient(ctx, "/v1/clients", name, &enrollment)
	return enrollment, err
}

// ListClients returns credential metadata, without tokens or verifiers.
func (c *Client) ListClients(ctx context.Context) ([]remote.Credential, error) {
	if c.Base != transport.SocketBase {
		return nil, errLocalAdmin
	}
	var credentials []remote.Credential
	err := c.Call(ctx, http.MethodGet, "/v1/clients", nil, &credentials)
	return credentials, err
}

// RevokeClient revokes the named credential on the serving host.
func (c *Client) RevokeClient(ctx context.Context, name string) error {
	return c.changeClient(ctx, "/v1/clients/revoke", name, &struct{}{})
}

func (c *Client) changeClient(ctx context.Context, path, name string, out any) error {
	if c.Base != transport.SocketBase {
		return errLocalAdmin
	}
	body, err := json.Marshal(wire.ClientNameRequest{Name: name})
	if err != nil {
		return err
	}
	return c.Call(ctx, http.MethodPost, path, body, out)
}

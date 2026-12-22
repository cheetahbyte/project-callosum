package client

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// Soma returns the host's Soma configuration and the progress of a sign-in.
func (c *Client) Soma(ctx context.Context) (runtime.SomaStatus, error) {
	var status runtime.SomaStatus
	err := c.call(ctx, http.MethodGet, "/v1/soma", nil, &status)
	return status, err
}

// SignInSoma begins a sign-in of the host at endpoint, or at the endpoint it
// uses when empty. Show the returned code, then read Soma until it ended.
func (c *Client) SignInSoma(ctx context.Context, endpoint string) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/sign-in", wire.SomaSignInRequest{Endpoint: endpoint})
}

// CancelSomaSignIn cancels the sign-in id. Unless it was already approved,
// it saves nothing.
func (c *Client) CancelSomaSignIn(ctx context.Context, id string) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/sign-in/cancel", wire.SomaCancelRequest{ID: id})
}

// ChooseSomaModel sets the default model of the host's Soma connection. With
// only empty values the host follows the Soma account's preferences.
func (c *Client) ChooseSomaModel(ctx context.Context, upstream, model, effort string) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/model", wire.SomaModelRequest{Upstream: upstream, Model: model, Effort: effort})
}

// DisconnectSoma makes the host forget its Soma connection and revoke that
// connection's token.
func (c *Client) DisconnectSoma(ctx context.Context) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/disconnect", struct{}{})
}

func (c *Client) changeSoma(ctx context.Context, path string, req any) (runtime.SomaStatus, error) {
	var status runtime.SomaStatus
	body, err := json.Marshal(req)
	if err != nil {
		return status, err
	}
	err = c.call(ctx, http.MethodPost, path, body, &status)
	return status, err
}

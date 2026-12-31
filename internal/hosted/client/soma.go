package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// ErrSomaEnrollmentUnverified means there is no valid key commitment from
// the invitation. No enrollment was started; use Connect Soma instead.
var ErrSomaEnrollmentUnverified = errors.New("the invitation does not commit a valid Soma key; connect Soma instead")

// ErrSomaEnrollmentUnavailable means the host or its Soma server does not
// support delegated enrollment.
var ErrSomaEnrollmentUnavailable = runtime.ErrSomaEnrollmentUnavailable

// ErrSomaKeyMismatch means the host returned a different key or an invalid
// approval ID. The client attempts to cancel and does not return approval data.
var ErrSomaKeyMismatch = errors.New("the Soma enrollment does not match the invitation or returned an invalid approval ID")

var somaApprovalID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// EnrollSoma starts delegated enrollment using a thumbprint committed in a
// trusted invitation. Only a verified start result is returned for approval.
func (c *Client) EnrollSoma(ctx context.Context, committed string, credentialExpiresAt int64) (runtime.SomaEnrollment, error) {
	if !inference.CheckThumbprint(committed) {
		return runtime.SomaEnrollment{}, ErrSomaEnrollmentUnverified
	}
	body, err := json.Marshal(wire.SomaEnrollRequest{CredentialExpiresAt: credentialExpiresAt})
	if err != nil {
		return runtime.SomaEnrollment{}, err
	}
	var result runtime.SomaEnrollment
	if err := c.Call(ctx, http.MethodPost, "/v1/soma/enroll", body, &result); err != nil {
		if e, ok := errors.AsType[*Error](err); ok && (e.Status == http.StatusNotFound || e.Code == wire.CodeSomaEnrollmentUnavailable) {
			return runtime.SomaEnrollment{}, ErrSomaEnrollmentUnavailable
		}
		return runtime.SomaEnrollment{}, err
	}
	if result.Thumbprint != committed || !somaApprovalID.MatchString(result.ApprovalID) {
		_, _ = c.CancelSomaSignIn(ctx, result.ID) // best effort; never offer approval
		return runtime.SomaEnrollment{}, ErrSomaKeyMismatch
	}
	return result, nil
}

// Soma returns the host's Soma configuration and the progress of a sign-in.
func (c *Client) Soma(ctx context.Context) (runtime.SomaStatus, error) {
	var status runtime.SomaStatus
	err := c.Call(ctx, http.MethodGet, "/v1/soma", nil, &status)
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
	err = c.Call(ctx, http.MethodPost, path, body, &status)
	return status, err
}

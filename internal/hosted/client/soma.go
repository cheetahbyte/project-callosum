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

var ErrSomaEnrollmentUnverified = errors.New("the invitation does not commit a valid Soma key; connect Soma instead")

var ErrSomaEnrollmentUnavailable = runtime.ErrSomaEnrollmentUnavailable

var ErrSomaKeyMismatch = errors.New("the Soma enrollment does not match the invitation or returned an invalid approval ID")

var somaApprovalID = regexp.MustCompile(`^[0-9a-f]{64}$`)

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
		_, _ = c.CancelSomaSignIn(ctx, result.ID)
		return runtime.SomaEnrollment{}, ErrSomaKeyMismatch
	}
	return result, nil
}

func (c *Client) Soma(ctx context.Context) (runtime.SomaStatus, error) {
	var status runtime.SomaStatus
	err := c.Call(ctx, http.MethodGet, "/v1/soma", nil, &status)
	return status, err
}

func (c *Client) SignInSoma(ctx context.Context, endpoint string) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/sign-in", wire.SomaSignInRequest{Endpoint: endpoint})
}

func (c *Client) CancelSomaSignIn(ctx context.Context, id string) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/sign-in/cancel", wire.SomaCancelRequest{ID: id})
}

func (c *Client) ChooseSomaModel(ctx context.Context, upstream, model, effort string) (runtime.SomaStatus, error) {
	return c.changeSoma(ctx, "/v1/soma/model", wire.SomaModelRequest{Upstream: upstream, Model: model, Effort: effort})
}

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

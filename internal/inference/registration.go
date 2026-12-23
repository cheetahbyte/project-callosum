package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// RoleInference is the only role a runtime registers: approved by an
// authority, it may run models and revoke itself (ADR 0016).
const RoleInference = "inference"

// MaxCredentialLifetime is the longest temporary registration Soma accepts.
const MaxCredentialLifetime = 24 * time.Hour

// ErrRegistrationUnsupported means the server does not offer delegated
// enrollment on this endpoint; connect Soma by device sign-in instead.
var ErrRegistrationUnsupported = errors.New("this Soma server does not offer delegated enrollment at this address; connect Soma instead")

var (
	approvalID = regexp.MustCompile(`^[0-9a-f]{64}$`)
	thumbprint = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Registration is a pending inference registration of one key. ApprovalID,
// Thumbprint and the expiries are what an authority needs to approve it; the
// device code stays inside.
type Registration struct {
	ApprovalID, Thumbprint string
	// ExpiresAt ends the request. CredentialExpiresAt ends the registration
	// once approved; zero is durable.
	ExpiresAt, CredentialExpiresAt time.Time
	Interval                       time.Duration

	endpoint, deviceCode string
	identity             *Identity
}

// Registered is a completed registration. It holds no secret: the key is
// the credential.
type Registered struct {
	ID         string // registration ID, to revoke it
	User       string
	ApprovedBy string
	// CredentialExpiresAt is zero for a durable registration.
	CredentialExpiresAt time.Time
}

// StartRegistration asks Soma's direct TLS listener at endpoint to register
// id's key for inference, ending at credentialExpires (zero for durable).
// Errors are safe to show and quote nothing Soma sent.
func StartRegistration(ctx context.Context, endpoint string, id *Identity, label string, credentialExpires time.Time) (Registration, error) {
	if err := ValidateConnection(Config{Endpoint: endpoint, Identity: id}); err != nil {
		return Registration{}, err
	}
	want, err := Thumbprint(id.Signer)
	if err != nil {
		return Registration{}, &InputError{Field: "token", Message: "the registered Soma key is unavailable"}
	}
	if len(label) > maxLabelBytes {
		label = strings.ToValidUTF8(label[:maxLabelBytes], "")
	}
	var reply struct {
		DeviceCode          string `json:"device_code"`
		ApprovalID          string `json:"approval_id"`
		Thumbprint          string `json:"thumbprint"`
		Interval            int    `json:"interval"`
		ExpiresIn           int    `json:"expires_in"`
		CredentialExpiresAt int64  `json:"credential_expires_at"`
	}
	status, err := postRegistration(ctx, endpoint, id, "/oauth/device/register", map[string]any{
		"client_id": signInClientID, "label": label, "role": RoleInference, "credential_expires_at": unixOrZero(credentialExpires),
	}, &reply)
	switch {
	case status == 0:
		return Registration{}, errors.New("the connection to Soma's direct TLS address failed; check the trusted Soma settings")
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		return Registration{}, ErrRegistrationUnsupported
	case status != http.StatusOK:
		return Registration{}, errors.New("the Soma server did not start the registration; try again later")
	case err != nil || reply.DeviceCode == "" || !approvalID.MatchString(reply.ApprovalID):
		return Registration{}, errors.New("the endpoint did not answer as a compatible Soma server")
	case reply.Thumbprint != want || reply.CredentialExpiresAt != unixOrZero(credentialExpires):
		// Soma saw another key or changed the expiry: nothing may be approved.
		return Registration{}, errors.New("the Soma server registered a different key or expiry than requested; check the trusted Soma settings")
	}
	return Registration{
		ApprovalID: reply.ApprovalID, Thumbprint: reply.Thumbprint,
		ExpiresAt:           time.Now().Add(seconds(reply.ExpiresIn, defaultSignInLifetime, maxSignInLifetime)),
		CredentialExpiresAt: fromUnix(reply.CredentialExpiresAt),
		Interval:            seconds(reply.Interval, defaultPollInterval, maxPollInterval),
		endpoint:            endpoint, deviceCode: reply.DeviceCode, identity: id,
	}, nil
}

// Poll asks once whether an authority approved the registration. The first
// answer after approval completes it, once. A completion that does not match
// what was requested is ErrSignInRefused with the registration, to revoke.
func (r Registration) Poll(ctx context.Context) (Registered, error) {
	var reply struct {
		RegistrationID      string `json:"registration_id"`
		User                string `json:"user"`
		Role                string `json:"role"`
		Thumbprint          string `json:"thumbprint"`
		ApprovalID          string `json:"approval_id"`
		CredentialExpiresAt int64  `json:"credential_expires_at"`
		ApprovedBy          string `json:"approved_by"`
		AccessToken         string `json:"access_token"`
		Error               string `json:"error"`
	}
	status, err := postRegistration(ctx, r.endpoint, r.identity, "/oauth/device/complete", map[string]any{"device_code": r.deviceCode}, &reply)
	switch {
	case status == 0 || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return Registered{}, ErrSignInUnavailable
	case status == http.StatusOK:
		done := Registered{ID: reply.RegistrationID, User: shownUser(reply.User, ""), ApprovedBy: reply.ApprovedBy, CredentialExpiresAt: fromUnix(reply.CredentialExpiresAt)}
		if err != nil || reply.RegistrationID == "" || strings.IndexFunc(reply.RegistrationID, func(c rune) bool { return c <= ' ' || c == '/' }) >= 0 {
			return Registered{}, ErrSignInRefused
		}
		if reply.AccessToken != "" || reply.Role != RoleInference || reply.Thumbprint != r.Thumbprint ||
			reply.ApprovalID != r.ApprovalID || reply.CredentialExpiresAt != unixOrZero(r.CredentialExpiresAt) {
			return done, ErrSignInRefused
		}
		return done, nil
	}
	switch reply.Error {
	case "authorization_pending":
		return Registered{}, ErrSignInPending
	case "slow_down":
		return Registered{}, ErrSignInSlowDown
	case "expired_token":
		return Registered{}, ErrSignInExpired
	case "access_denied":
		return Registered{}, ErrSignInDenied
	}
	return Registered{}, ErrSignInRefused
}

// Discard revokes a registration nobody will use. It reports whether Soma
// confirmed that.
func (r Registration) Discard(ctx context.Context, done Registered) bool {
	return done.ID != "" && RevokeToken(ctx, Config{Endpoint: r.endpoint, Identity: r.identity}, done.ID)
}

func postRegistration(ctx context.Context, endpoint string, id *Identity, path string, payload map[string]any, dest any) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc, err := httpClient(Config{Identity: id})
	if err != nil {
		return 0, err
	}
	res, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode, json.NewDecoder(io.LimitReader(res.Body, maxSignInBytes)).Decode(dest)
}

// CheckThumbprint reports whether s is a key thumbprint as Soma writes it.
func CheckThumbprint(s string) bool { return thumbprint.MatchString(s) }

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

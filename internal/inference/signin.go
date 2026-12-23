package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	signInClientID  = "callosum"
	deviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"
	maxSignInBytes  = 64 << 10

	// ScopeInference limits a token to finding and running models, reading
	// the account's preferences and revoking itself.
	ScopeInference = "inference"
	maxLabelBytes  = 256 // Soma's limit

	defaultSignInLifetime = 10 * time.Minute
	maxSignInLifetime     = 30 * time.Minute
	defaultPollInterval   = 5 * time.Second
	maxPollInterval       = time.Minute
)

// Answers of DeviceSignIn.Poll while there is no token.
var (
	// ErrSignInPending means nobody approved the code yet.
	ErrSignInPending = errors.New("the sign-in is not approved yet")
	// ErrSignInSlowDown is ErrSignInPending with a request to poll less often.
	ErrSignInSlowDown = errors.New("the sign-in is polled too often")
	// ErrSignInUnavailable means Soma gave no usable answer; polling may go on.
	ErrSignInUnavailable = errors.New("Soma did not answer") //nolint:staticcheck // ST1005: Soma is a name.
	// ErrSignInExpired means the code can no longer be approved.
	ErrSignInExpired = errors.New("the code expired")
	// ErrSignInDenied means the sign-in was refused by the user.
	ErrSignInDenied = errors.New("the sign-in was denied")
	// ErrSignInUnscoped means Soma issued a token that is not limited to
	// inference, as versions without scopes do. It must not be used.
	ErrSignInUnscoped = errors.New("the token is not limited to inference")
	// ErrSignInRefused means that this sign-in cannot complete.
	ErrSignInRefused = errors.New("the sign-in could not be completed")
)

var userCode = regexp.MustCompile(`^[A-Za-z0-9-]{4,32}$`)

// DeviceSignIn is one device authorization a Soma server issued (RFC 8628,
// as described in Soma's docs/server.md).
type DeviceSignIn struct {
	// UserCode is what the user enters at VerificationURL, a page of the
	// same server.
	UserCode, VerificationURL string
	// VerificationURLComplete is that page with the code filled in, or "".
	// Opening it approves nothing.
	VerificationURLComplete string
	Lifetime, Interval      time.Duration

	endpoint, deviceCode string
}

// DeviceToken is the credential of an approved sign-in.
type DeviceToken struct {
	Token string
	ID    string // names the token at Soma, to revoke it
	User  string // for display, or ""
}

// CheckEndpoint checks a Soma endpoint locally: https, or http on a loopback
// address, without credentials, query or fragment.
func CheckEndpoint(endpoint string) error { return checkEndpoint(endpoint) }

// StartDeviceSignIn asks the Soma server at endpoint for a code to approve a
// token limited to inference. label names the token in Soma. Errors are safe to show and quote nothing Soma sent.
func StartDeviceSignIn(ctx context.Context, endpoint, label string) (DeviceSignIn, error) {
	if err := checkEndpoint(endpoint); err != nil {
		return DeviceSignIn{}, err
	}
	if len(label) > maxLabelBytes {
		label = strings.ToValidUTF8(label[:maxLabelBytes], "")
	}
	var reply struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		CompleteURI     string `json:"verification_uri_complete"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	status, err := postSignIn(ctx, endpoint, "/oauth/device", map[string]string{
		"client_id": signInClientID, "label": label, "scope": ScopeInference,
	}, &reply)
	switch {
	case status == 0:
		return DeviceSignIn{}, errors.New("the connection to Soma failed; check the endpoint")
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed || status == http.StatusUnauthorized:
		return DeviceSignIn{}, errors.New("this Soma server does not offer device sign-in; check the endpoint")
	case status != http.StatusOK:
		return DeviceSignIn{}, errors.New("Soma did not start a sign-in; try again later") //nolint:staticcheck // ST1005: Soma is a name.
	case err != nil || reply.DeviceCode == "" || !userCode.MatchString(reply.UserCode):
		return DeviceSignIn{}, errors.New("the endpoint did not answer as a compatible Soma server")
	case !samePlace(endpoint, reply.VerificationURI):
		return DeviceSignIn{}, errors.New("Soma named an approval page outside its own address; check the endpoint and the proxy in front of it") //nolint:staticcheck // ST1005: Soma is a name.
	}
	complete := reply.CompleteURI
	if complete != reply.VerificationURI+"?user_code="+url.QueryEscape(reply.UserCode) {
		complete = "" // the user types the code instead
	}
	return DeviceSignIn{
		UserCode: reply.UserCode, VerificationURL: reply.VerificationURI, VerificationURLComplete: complete,
		Lifetime: seconds(reply.ExpiresIn, defaultSignInLifetime, maxSignInLifetime),
		Interval: seconds(reply.Interval, defaultPollInterval, maxPollInterval),
		endpoint: endpoint, deviceCode: reply.DeviceCode,
	}, nil
}

// Poll asks once whether the sign-in was approved. Soma issues the token
// with the first answer after the approval and forgets the sign-in. With
// ErrSignInUnscoped it returns the token too, only for Discard.
func (d DeviceSignIn) Poll(ctx context.Context) (DeviceToken, error) {
	var reply struct {
		AccessToken string `json:"access_token"`
		TokenID     string `json:"token_id"`
		User        string `json:"user"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
	}
	status, err := postSignIn(ctx, d.endpoint, "/oauth/token",
		map[string]string{"grant_type": deviceGrantType, "device_code": d.deviceCode, "client_id": signInClientID}, &reply)
	switch {
	case status == 0 || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return DeviceToken{}, ErrSignInUnavailable
	case status == http.StatusOK:
		token := strings.TrimSpace(reply.AccessToken)
		if err != nil || ValidateConnection(Config{Endpoint: d.endpoint, Token: token}) != nil {
			return DeviceToken{}, ErrSignInRefused
		}
		issued := DeviceToken{Token: token, ID: reply.TokenID, User: shownUser(reply.User, token)}
		if reply.Scope != ScopeInference {
			return issued, ErrSignInUnscoped
		}
		return issued, nil
	}
	switch reply.Error {
	case "authorization_pending":
		return DeviceToken{}, ErrSignInPending
	case "slow_down":
		return DeviceToken{}, ErrSignInSlowDown
	case "expired_token":
		return DeviceToken{}, ErrSignInExpired
	case "access_denied":
		return DeviceToken{}, ErrSignInDenied
	}
	return DeviceToken{}, ErrSignInRefused
}

// Discard revokes a token this sign-in issued but nobody will use. It reports
// whether Soma confirmed that; otherwise the token stays listed in Soma.
func (d DeviceSignIn) Discard(ctx context.Context, t DeviceToken) bool {
	return RevokeToken(ctx, Config{Endpoint: d.endpoint, Token: t.Token}, t.ID)
}

// RevokeToken lets the token of cfg revoke itself, and no other token. id
// names it at Soma; when empty, Soma is asked for it. It reports whether the
// token no longer works.
func RevokeToken(ctx context.Context, cfg Config, id string) bool {
	if id == "" {
		var who struct {
			TokenID string `json:"token_id"`
		}
		reason := fetchCatalog(ctx, cfg, "/v1/whoami", &who)
		if reason != "" || who.TokenID == "" {
			return reason == credentialRejected
		}
		id = who.TokenID
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, strings.TrimRight(cfg.Endpoint, "/")+"/v1/tokens/"+url.PathEscape(id), nil)
	if err != nil {
		return false
	}
	setSomaHeaders(req, cfg)
	hc, err := httpClient(cfg)
	if err != nil {
		return false
	}
	res, err := hc.Do(req)
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode/100 == 2 || res.StatusCode == http.StatusUnauthorized
}

// CheckCredential asks Soma whom the token of cfg belongs to, without an
// upstream or model. reason is empty when Soma accepted it, and safe to show
// otherwise; rejected says that Soma does not accept the token.
func CheckCredential(ctx context.Context, cfg Config) (user string, rejected bool, reason string) {
	if err := ValidateConnection(cfg); err != nil {
		return "", false, err.Error()
	}
	var who struct {
		User string `json:"user"`
	}
	if reason = fetchCatalog(ctx, cfg, "/v1/whoami", &who); reason != "" {
		return "", reason == credentialRejected, reason
	}
	return shownUser(who.User, cfg.Token), false, ""
}

// postSignIn posts payload and decodes the JSON answer. status is 0 without
// an answer. The body carries secrets, so no redirect is followed.
func postSignIn(ctx context.Context, endpoint, path string, payload map[string]string, dest any) (status int, err error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := noRedirects().Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode, json.NewDecoder(io.LimitReader(res.Body, maxSignInBytes)).Decode(dest)
}

func noRedirects() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// samePlace reports whether page is on the scheme, host and port of endpoint.
func samePlace(endpoint, page string) bool {
	e, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	p, err := url.Parse(page)
	return err == nil && p.User == nil && p.Scheme == e.Scheme && strings.EqualFold(p.Hostname(), e.Hostname()) && port(p) == port(e)
}

func port(u *url.URL) string {
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "http":
		return "80"
	}
	return "443"
}

func seconds(n int, fallback, limit time.Duration) time.Duration {
	if n <= 0 {
		return fallback
	}
	return time.Duration(min(n, int(limit/time.Second))) * time.Second
}

func shownUser(user, token string) string {
	if len(user) > 128 || token != "" && strings.Contains(user, token) || strings.IndexFunc(user, unicode.IsControl) >= 0 {
		return ""
	}
	return user
}

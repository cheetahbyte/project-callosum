package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	expirySkew   = 30 * time.Second
	refreshLimit = 30 * time.Second
	maxBody      = 1 << 20
)

// tokenAuth is the Authorizer of one HTTP server, backed by mcp-auth.json.
type tokenAuth struct {
	root, name, url string
	mu              sync.Mutex
}

func authorizerFor(root string) func(ServerConfig) Authorizer {
	return func(c ServerConfig) Authorizer { return &tokenAuth{root: root, name: c.Name, url: c.URL} }
}

func (a *tokenAuth) Token(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok, err := LoadCredentials(a.root, a.name, a.url)
	if err != nil || !ok {
		return "", err
	}
	if c.Expires == 0 || time.Now().Add(expirySkew).UnixMilli() < c.Expires {
		return c.Access, nil
	}
	tok, ok, err := a.refresh(ctx, c.Access)
	if err != nil || !ok {
		return "", err
	}
	return tok, nil
}

func (a *tokenAuth) Refresh(ctx context.Context, rejected string) (string, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refresh(ctx, rejected)
}

// refresh trades the refresh token for new tokens, unless another process
// already replaced the rejected access token. The file lock is held across
// the request so that a rotating refresh token is not spent twice.
func (a *tokenAuth) refresh(ctx context.Context, rejected string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshLimit)
	defer cancel()
	if err := os.MkdirAll(a.root, 0o700); err != nil {
		return "", false, err
	}
	lock, err := os.OpenFile(filepath.Join(a.root, "mcp-auth.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", false, fmt.Errorf("locking %s: %w", lock.Name(), err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	c, ok, err := LoadCredentials(a.root, a.name, a.url)
	if err != nil || !ok {
		return "", false, err
	}
	if c.Access != rejected && (c.Expires == 0 || time.Now().Add(expirySkew).UnixMilli() < c.Expires) {
		return c.Access, true, nil
	}
	if c.Refresh == "" || c.TokenEndpoint == "" {
		return "", false, nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.Refresh},
		"client_id":     {c.ClientID},
		"resource":      {canonicalResource(a.url)},
	}
	if c.ClientSecret != "" {
		form.Set("client_secret", c.ClientSecret)
	}
	tr, err := postToken(ctx, c.TokenEndpoint, form)
	var rejectedGrant *grantError
	if errors.As(err, &rejectedGrant) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	c.Access = tr.AccessToken
	if tr.RefreshToken != "" {
		c.Refresh = tr.RefreshToken
	}
	c.Expires = tr.expiry()
	err = updateLocked(a.root, func(all map[string]Credentials) error {
		all[a.name] = c
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return c.Access, true, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (t tokenResponse) expiry() int64 {
	if t.ExpiresIn <= 0 {
		return 0
	}
	return time.Now().Add(time.Duration(t.ExpiresIn) * time.Second).UnixMilli()
}

// grantError is the token endpoint refusing a grant (HTTP 400 or 401).
type grantError struct{ code string }

func (e *grantError) Error() string { return "the authorization server refused the grant: " + e.code }

// postToken sends a token request. Nothing from the request or a token from
// the response is put into an error.
func postToken(ctx context.Context, endpoint string, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("token request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return tokenResponse{}, &grantError{clean(e.Error)}
	}
	if resp.StatusCode != http.StatusOK {
		return tokenResponse{}, fmt.Errorf("the token endpoint answered HTTP %d", resp.StatusCode)
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil || tr.AccessToken == "" {
		return tokenResponse{}, errors.New("the token endpoint sent no access token")
	}
	return tr, nil
}

// clean keeps the characters of an OAuth error code.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == ' ' || r == '.' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// canonicalResource is the resource indicator of a server: its URL without
// fragment or trailing slash.
func canonicalResource(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Fragment = ""
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	return strings.TrimSuffix(u.String(), "/")
}

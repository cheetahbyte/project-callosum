package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	tokenExpirySkew   = 30 * time.Second
	tokenRefreshLimit = 30 * time.Second
	signInLockPoll    = 50 * time.Millisecond
	maxTokenResponse  = 1 << 20
)

var (
	errSignInNeeded     = &notRunError{reason: "needs a new sign-in, which the user does with `axon mcp login`", probe: ProbeLoginRequired}
	errSignInUnreadable = &notRunError{reason: "has an Axon sign-in that cannot be read safely"}
	errSignInRefresh    = &notRunError{reason: "has an expired or rejected Axon sign-in that could not be refreshed"}
)

type axonSignIn struct {
	root, workspace, name, url string
}

type axonCredentials struct {
	URL           string `json:"url"`
	TokenEndpoint string `json:"tokenEndpoint"`
	ClientID      string `json:"clientId"`
	ClientSecret  string `json:"clientSecret,omitempty"`
	Access        string `json:"access"`
	Refresh       string `json:"refresh,omitempty"`
	Expires       int64  `json:"expires,omitempty"`
}

func (c axonCredentials) fresh() bool {
	return c.Expires == 0 || time.Now().Add(tokenExpirySkew).UnixMilli() < c.Expires
}

func (a *axonSignIn) path() string { return filepath.Join(a.root, "mcp-auth.json") }

func (a *axonSignIn) read() (all map[string]json.RawMessage, c axonCredentials, err error) {
	raw, err := readAxonFile(a.path(), a.workspace)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, c, nil
	}
	if err != nil || json.Unmarshal(raw, &all) != nil {
		return nil, c, errSignInUnreadable
	}
	entry, ok := all[a.name]
	if !ok {
		return all, c, nil
	}
	if json.Unmarshal(entry, &c) != nil {
		return nil, axonCredentials{}, errSignInUnreadable
	}
	if c.URL != a.url {
		return all, axonCredentials{}, nil
	}
	return all, c, nil
}

func (a *axonSignIn) token(ctx context.Context) (string, error) {
	_, c, err := a.read()
	if err != nil || c.Access == "" || c.fresh() {
		return c.Access, err
	}
	return a.renew(ctx, c.Access)
}

func (a *axonSignIn) renew(ctx context.Context, rejected string) (string, error) {
	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		token, err := a.refresh(ctx, rejected)
		done <- result{token, err}
	}()
	select {
	case r := <-done:
		return r.token, r.err
	case <-ctx.Done():
		return "", errSignInRefresh
	}
}

func (a *axonSignIn) refresh(ctx context.Context, rejected string) (string, error) {
	lock, err := a.lock(ctx)
	if err != nil {
		return "", errSignInRefresh
	}
	defer func() { _ = lock.Close() }()
	all, c, err := a.read()
	switch {
	case err != nil:
		return "", err
	case c.Access == "":
		return "", errSignInNeeded
	case c.Access != rejected && c.fresh():
		return c.Access, nil
	case c.Refresh == "" || !secureEndpoint(c.TokenEndpoint):
		return "", errSignInNeeded
	case ctx.Err() != nil:
		return "", errSignInRefresh
	}
	exchange, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenRefreshLimit)
	defer cancel()
	if err = c.exchange(exchange); err != nil {
		return "", err
	}
	if all[a.name], err = json.Marshal(c); err != nil { //nolint:gosec // G117: Axon's credential store keeps the client secret by design.
		return "", errSignInRefresh
	}
	if err = a.save(all); err != nil {
		return "", errSignInRefresh
	}
	return c.Access, nil
}

func (a *axonSignIn) lock(ctx context.Context) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(a.root, "mcp-auth.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		held, err := tryLock(f)
		if err == nil && held {
			return f, nil
		}
		if err == nil {
			select {
			case <-time.After(signInLockPoll):
				continue
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		_ = f.Close()
		return nil, err
	}
}

func (a *axonSignIn) save(all map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(a.root, ".mcp-auth-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = os.Rename(f.Name(), a.path())
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func secureEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http" && loopback(u.Hostname()))
}

func (c *axonCredentials) exchange(ctx context.Context) error {
	form := url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {c.Refresh},
		"client_id": {c.ClientID}, "resource": {canonicalResource(c.URL)},
	}
	if c.ClientSecret != "" {
		form.Set("client_secret", c.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return errSignInRefresh
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errSignInRefresh
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		return errSignInNeeded
	}
	var granted struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse))
	if err != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(body, &granted) != nil || granted.Access == "" {
		return errSignInRefresh
	}
	c.Access, c.Expires = granted.Access, 0
	if granted.Refresh != "" {
		c.Refresh = granted.Refresh
	}
	if granted.Expires > 0 {
		c.Expires = time.Now().Add(time.Duration(granted.Expires) * time.Second).UnixMilli()
	}
	return nil
}

func canonicalResource(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	return strings.TrimSuffix(u.String(), "/")
}

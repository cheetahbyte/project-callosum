package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cheetahbyte/soma/pkg/auth"
)

const (
	loginLimit      = 5 * time.Minute
	protocolVersion = "2025-11-25"
	clientName      = "axon"
)

// LoginOptions controls browser launch and progress output during OAuth login.
type LoginOptions struct {
	OpenBrowser bool
	Out         io.Writer // where the URL and progress are printed
}

type authServer struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
}

// Login runs the MCP authorization flow for an HTTP server and stores the
// registered client and the tokens in <root>/mcp-auth.json.
func Login(ctx context.Context, root string, cfg ServerConfig, o LoginOptions) error { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if cfg.Stdio() {
		return fmt.Errorf("server %q is a stdio server; stdio servers take their credentials from env in mcp.json", cfg.Name)
	}
	if hasAuthorizationHeader(cfg) {
		return fmt.Errorf("server %q sends an Authorization header from mcp.json, so it does not use OAuth", cfg.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, loginLimit)
	defer cancel()

	challenge, needed, err := probe(ctx, cfg)
	if err != nil {
		return err
	}
	if !needed {
		return fmt.Errorf("server %q does not ask for authorization, so there is nothing to log in to", cfg.Name)
	}
	issuer, scope, err := discoverIssuer(ctx, cfg.URL, challenge)
	if err != nil {
		return err
	}
	as, err := discoverAuthServer(ctx, issuer)
	if err != nil {
		return err
	}
	if !contains(as.CodeChallengeMethods, "S256") {
		return errors.New("the authorization server does not advertise PKCE with S256, so axon will not continue")
	}
	if as.RegistrationEndpoint == "" {
		return errors.New("the authorization server has no registration endpoint; dynamic client registration is the only supported way to get a client")
	}
	for _, e := range []string{as.AuthorizationEndpoint, as.TokenEndpoint, as.RegistrationEndpoint} {
		if err := secureEndpoint(e); err != nil {
			return err
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening for the sign-in: %w", err)
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)
	clientID, clientSecret, err := register(ctx, as.RegistrationEndpoint, redirect)
	if err != nil {
		_ = ln.Close()
		return err
	}
	verifier, err := auth.RandomSecret()
	if err != nil {
		_ = ln.Close()
		return err
	}
	state, err := auth.RandomSecret()
	if err != nil {
		_ = ln.Close()
		return err
	}
	sum := sha256.Sum256([]byte(verifier))
	resource := canonicalResource(cfg.URL)
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
		"resource":              {resource},
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	authorize, err := withQuery(as.AuthorizationEndpoint, q)
	if err != nil {
		_ = ln.Close()
		return err
	}

	codes := make(chan callbackResult, 1)
	srv := &http.Server{Handler: &callback{state: state, done: codes}, ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer scancel()
		if srv.Shutdown(sctx) != nil {
			_ = srv.Close()
		}
	}()

	_, _ = fmt.Fprintf(o.Out, "Open this URL to sign in to %s:\n%s\n", cfg.Name, authorize)
	if o.OpenBrowser {
		if err := auth.OpenURL(authorize); err != nil {
			_, _ = fmt.Fprintln(o.Out, "Could not open a browser; open the URL above yourself.")
		}
	}
	_, _ = fmt.Fprintln(o.Out, "Waiting for the sign-in to finish…")

	var code string
	select {
	case r := <-codes:
		if r.err != nil {
			return r.err
		}
		code = r.code
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("the sign-in did not finish within %s", loginLimit)
		}
		return ctx.Err()
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"code_verifier": {verifier},
		"resource":      {resource},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	tr, err := postToken(ctx, as.TokenEndpoint, form)
	var refused *grantError
	if errors.As(err, &refused) {
		return fmt.Errorf("the authorization server refused the sign-in (%s)", refused.code)
	}
	if err != nil {
		return err
	}
	return updateCredentials(root, func(all map[string]Credentials) error {
		all[cfg.Name] = Credentials{
			URL: cfg.URL, TokenEndpoint: as.TokenEndpoint, ClientID: clientID, ClientSecret: clientSecret,
			Access: tr.AccessToken, Refresh: tr.RefreshToken, Expires: tr.expiry(),
		}
		return nil
	})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func withQuery(endpoint string, q url.Values) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	existing := u.Query()
	for k, v := range q {
		existing[k] = v
	}
	u.RawQuery = existing.Encode()
	return u.String(), nil
}

// secureEndpoint refuses to send credentials over plain HTTP to anything but the local machine.
func secureEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("the authorization server named an invalid endpoint %q", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		if ip := net.ParseIP(u.Hostname()); u.Hostname() == "localhost" || ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("the authorization server endpoint %s is not HTTPS", raw)
}

// probe sends an unauthenticated initialize to learn whether the server
// wants authorization, and returns its WWW-Authenticate challenge.
func probe(ctx context.Context, cfg ServerConfig) (challenge string, needed bool, err error) {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": clientName, "version": "1"},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return "", false, err
	}
	for k, v := range cfg.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("reaching %s: %w", cfg.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode == http.StatusUnauthorized {
		return resp.Header.Get("WWW-Authenticate"), true, nil
	}
	if resp.StatusCode >= 400 {
		return "", false, fmt.Errorf("the server answered HTTP %d to an unauthenticated request, not 401", resp.StatusCode)
	}
	return "", false, nil
}

// challengeParam returns the value of a quoted or bare auth-param.
func challengeParam(header, name string) string {
	lower := strings.ToLower(header)
	for from := 0; ; {
		i := strings.Index(lower[from:], name+"=")
		if i < 0 {
			return ""
		}
		i += from
		if i > 0 && lower[i-1] != ' ' && lower[i-1] != ',' {
			from = i + 1
			continue
		}
		rest := header[i+len(name)+1:]
		if strings.HasPrefix(rest, `"`) {
			if j := strings.IndexByte(rest[1:], '"'); j >= 0 {
				return rest[1 : 1+j]
			}
			return ""
		}
		if j := strings.IndexAny(rest, ", "); j >= 0 {
			return rest[:j]
		}
		return rest
	}
}

func getJSON(ctx context.Context, target string, v any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return false, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if json.Unmarshal(body, v) != nil {
		return false, nil
	}
	return true, nil
}

// discoverIssuer finds the authorization server of the MCP server through
// its protected resource metadata, and the scope the 401 asked for. A server
// without that metadata is taken to be its own authorization server.
func discoverIssuer(ctx context.Context, serverURL, challenge string) (issuer, scope string, err error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", "", err
	}
	origin := u.Scheme + "://" + u.Host
	scope = challengeParam(challenge, "scope")
	var candidates []string
	if m := challengeParam(challenge, "resource_metadata"); m != "" {
		candidates = append(candidates, m)
	}
	if p := strings.TrimSuffix(u.Path, "/"); p != "" {
		candidates = append(candidates, origin+"/.well-known/oauth-protected-resource"+p)
	}
	candidates = append(candidates, origin+"/.well-known/oauth-protected-resource")
	for _, c := range candidates {
		var prm struct {
			AuthorizationServers []string `json:"authorization_servers"`
			ScopesSupported      []string `json:"scopes_supported"`
		}
		ok, err := getJSON(ctx, c, &prm)
		if err != nil {
			return "", "", fmt.Errorf("reading the protected resource metadata: %w", err)
		}
		if ok && len(prm.AuthorizationServers) > 0 {
			if scope == "" {
				scope = strings.Join(prm.ScopesSupported, " ")
			}
			return prm.AuthorizationServers[0], scope, nil
		}
	}
	return origin, scope, nil
}

// discoverAuthServer reads the authorization server metadata at the
// endpoints the MCP specification lists, in its order.
func discoverAuthServer(ctx context.Context, issuer string) (authServer, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return authServer{}, fmt.Errorf("invalid authorization server %q", issuer)
	}
	origin := u.Scheme + "://" + u.Host
	path := strings.TrimSuffix(u.Path, "/")
	var candidates []string
	if path == "" {
		candidates = []string{origin + "/.well-known/oauth-authorization-server", origin + "/.well-known/openid-configuration"}
	} else {
		candidates = []string{
			origin + "/.well-known/oauth-authorization-server" + path,
			origin + "/.well-known/openid-configuration" + path,
			origin + path + "/.well-known/openid-configuration",
		}
	}
	for _, c := range candidates {
		var as authServer
		ok, err := getJSON(ctx, c, &as)
		if err != nil {
			return authServer{}, fmt.Errorf("reading the authorization server metadata: %w", err)
		}
		if ok && as.AuthorizationEndpoint != "" && as.TokenEndpoint != "" {
			return as, nil
		}
	}
	return authServer{}, fmt.Errorf("found no authorization server metadata for %s", issuer)
}

func register(ctx context.Context, endpoint, redirect string) (id, secret string, err error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":                clientName,
		"redirect_uris":              []string{redirect},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("registering a client: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("the authorization server refused to register a client (HTTP %d)", resp.StatusCode)
	}
	var r struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if json.Unmarshal(data, &r) != nil || r.ClientID == "" {
		return "", "", errors.New("the authorization server sent no client id")
	}
	return r.ClientID, r.ClientSecret, nil
}

type callbackResult struct {
	code string
	err  error
}

// callback serves the redirect. A request with the wrong state changes
// nothing; the first one with the right state decides the login.
type callback struct {
	state string
	done  chan<- callbackResult
	used  atomic.Bool
}

func (cb *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/callback" {
		auth.Page(w, http.StatusNotFound, "Not found.")
		return
	}
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(cb.state)) != 1 {
		auth.Page(w, http.StatusBadRequest, "This sign-in link does not belong to the running login.")
		return
	}
	if q.Get("error") == "" && q.Get("code") == "" {
		auth.Page(w, http.StatusBadRequest, "The sign-in link has no authorization code.")
		return
	}
	if !cb.used.CompareAndSwap(false, true) {
		auth.Page(w, http.StatusConflict, "This sign-in has already been handled.")
		return
	}
	if failure := q.Get("error"); failure != "" {
		auth.Page(w, http.StatusBadRequest, "The sign-in failed. Return to the terminal for details.")
		cb.done <- callbackResult{err: fmt.Errorf("the sign-in failed: %s", clean(failure))}
		return
	}
	auth.Page(w, http.StatusOK, "Signed in. You can close this page.")
	cb.done <- callbackResult{code: q.Get("code")}
}

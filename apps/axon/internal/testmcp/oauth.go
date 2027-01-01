package testmcp

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
)

// OAuth is a scripted authorization server for MCP servers, served from the
// same origin as the MCP endpoint through Options.Extra.
type OAuth struct {
	mu        sync.Mutex
	challenge map[string]string // code -> PKCE challenge
	access    map[string]bool
	n         int
	expiresIn int
	noPKCE    bool
}

// NewOAuth creates a test OAuth server configuration with PKCE enabled.
func NewOAuth() *OAuth {
	return &OAuth{challenge: map[string]string{}, access: map[string]bool{}, expiresIn: 3600}
}

// WithoutPKCE leaves code_challenge_methods_supported out of the metadata.
func (o *OAuth) WithoutPKCE() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.noPKCE = true
}

// Valid reports whether an Authorization header carries a valid access token.
func (o *OAuth) Valid(authorization string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	const prefix = "Bearer "
	return len(authorization) > len(prefix) && authorization[:len(prefix)] == prefix && o.access[authorization[len(prefix):]]
}

func (o *OAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := "http://" + r.Host
	switch r.URL.Path {
	case "/.well-known/oauth-protected-resource":
		writeJSON(w, map[string]any{"resource": origin + "/mcp", "authorization_servers": []string{origin}, "scopes_supported": []string{"read"}})
	case "/.well-known/oauth-authorization-server":
		meta := map[string]any{
			"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token",
			"registration_endpoint": origin + "/register",
		}
		o.mu.Lock()
		noPKCE := o.noPKCE
		o.mu.Unlock()
		if !noPKCE {
			meta["code_challenge_methods_supported"] = []string{"S256"}
		}
		writeJSON(w, meta)
	case "/register":
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, map[string]any{"client_id": "client-1"})
	case "/authorize":
		o.authorize(w, r)
	case "/token":
		o.token(w, r)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// authorize approves at once and redirects to the client, as a browser would after consent.
func (o *OAuth) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o.mu.Lock()
	o.n++
	code := "code-" + strconv.Itoa(o.n)
	o.challenge[code] = q.Get("code_challenge")
	o.mu.Unlock()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("client_id") != "client-1" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	rq := redirect.Query()
	rq.Set("code", code)
	rq.Set("state", q.Get("state"))
	redirect.RawQuery = rq.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound) // #nosec G710 -- redirect target is controlled by the test OAuth flow
}

func (o *OAuth) token(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	o.mu.Lock()
	defer o.mu.Unlock()
	fail := func(code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"error":%q}`, code)
	}
	if form.Get("client_id") != "client-1" || form.Get("resource") == "" {
		fail("invalid_client")
		return
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		want, ok := o.challenge[form.Get("code")]
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != want || form.Get("redirect_uri") == "" {
			fail("invalid_grant")
			return
		}
		delete(o.challenge, form.Get("code"))
	default:
		fail("unsupported_grant_type")
		return
	}
	o.n++
	access, refresh := "at-"+strconv.Itoa(o.n), "rt-"+strconv.Itoa(o.n)
	o.access[access] = true
	writeJSON(w, map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": o.expiresIn})
}

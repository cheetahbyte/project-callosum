// Package somatest is a loopback Soma server for tests: device sign-in, one
// account per user, account preferences and scripted replies, as described in
// Soma's docs/server.md. It contacts nothing and issues made-up tokens.
package somatest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// TokenPrefix starts every token, to search outputs for.
const TokenPrefix = "somatest-secret-"

// Server is one Soma server. Each user has the upstream "USER-upstream" with
// the models "USER-model", with every effort, and "USER-other", with off and low.
type Server struct {
	URL string
	tb  testing.TB

	mu           sync.Mutex
	n            int
	devices      map[string]*device     // by device code
	tokens       map[string]grant       // by valid token
	preferences  map[string]Preferences // by user
	turns        []Turn
	discarded    int
	approval     string // overrides the approval page
	complete     string // overrides the approval page with the code
	onIssue      func()
	unscoped     bool
	keepsTokens  bool
	noPreference int // the status of refused preference reads, or 0
}

// Preferences are the defaults of one account.
type Preferences struct {
	Upstream        string `json:"upstream"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort"`
}

type grant struct{ user, scope string }

// Turn is one model request the server accepted.
type Turn struct{ User, Upstream, Model, Effort string }

type device struct {
	userCode, scope, user, refusal string
}

// New starts a server that ends with the test.
func New(tb testing.TB) *Server {
	tb.Helper()
	s := &Server{tb: tb, devices: map[string]*device{}, tokens: map[string]grant{}, preferences: map[string]Preferences{}}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	// The device handler builds approval links from URL, so set it before serving.
	s.URL = "http://" + srv.Listener.Addr().String()
	srv.Start()
	tb.Cleanup(srv.Close)
	return s
}

// Approve lets user approve the code.
func (s *Server) Approve(userCode, user string) { s.decide(userCode, device{user: user}) }

// Grant issues a token with full access, as one configured by hand has.
func (s *Server) Grant(user string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	token := fmt.Sprintf("%smanual-%d", TokenPrefix, s.n)
	s.tokens[token] = grant{user: user}
	return token
}

// Refuse makes the next poll for the code fail with an OAuth error, such as
// "access_denied" or "expired_token".
func (s *Server) Refuse(userCode, oauthError string) { s.decide(userCode, device{refusal: oauthError}) }

func (s *Server) decide(userCode string, d device) {
	s.tb.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, known := range s.devices {
		if known.userCode == userCode {
			known.user, known.refusal = d.user, d.refusal
			return
		}
	}
	s.tb.Errorf("no sign-in has the code %q", userCode)
}

// Revoke revokes every token of user.
func (s *Server) Revoke(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, g := range s.tokens {
		if g.user == user {
			delete(s.tokens, token)
		}
	}
}

// ApprovalPage makes later sign-ins name page instead of the server's own.
func (s *Server) ApprovalPage(page string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approval = page
}

// CompletePage makes later sign-ins name page as the approval page that
// already has the code.
func (s *Server) CompletePage(page string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.complete = page
}

// Unscoped makes the server behave like a Soma version without scopes: it
// ignores the requested scope, issues tokens with full access and names no
// approval page with the code.
func (s *Server) Unscoped() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unscoped = true
}

// RefuseRevocation makes the server fail when a client revokes its token.
func (s *Server) RefuseRevocation() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keepsTokens = true
}

// Prefer sets the preferences of user's account.
func (s *Server) Prefer(user string, p Preferences) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.preferences[user] = p
}

// FailPreferences answers preference reads with status; 0 serves them again.
func (s *Server) FailPreferences(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noPreference = status
}

// OnIssue calls f after a token was issued and before it is sent.
func (s *Server) OnIssue(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onIssue = f
}

// Live returns the number of valid tokens.
func (s *Server) Live() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tokens)
}

// Discarded returns how many tokens a client revoked itself.
func (s *Server) Discarded() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discarded
}

// Turns returns the model requests so far.
func (s *Server) Turns() []Turn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Turn(nil), s.turns...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(wire.HeaderProtocol, "2")
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "POST /oauth/device":
		s.startDevice(w, r)
		return
	case "POST /oauth/token":
		s.issue(w, r)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	g := s.tokens[token]
	preferences, noPreference, keepsTokens := s.preferences[g.user], s.noPreference, s.keepsTokens
	s.mu.Unlock()
	user := g.user
	if user == "" {
		// Echo the credential, as a careless server might.
		reply(w, http.StatusUnauthorized, wire.Error{Kind: "auth", Status: http.StatusUnauthorized, Message: "unknown token " + token})
		return
	}
	switch {
	case g.scope == "inference" && !inferenceRoute(r.URL.Path, token):
		reply(w, http.StatusForbidden, wire.Error{Kind: "auth", Status: http.StatusForbidden, Message: "token restricted to inference"})
	case r.URL.Path == "/v1/preferences" && noPreference != 0:
		w.WriteHeader(noPreference)
	case r.URL.Path == "/v1/preferences":
		reply(w, http.StatusOK, preferences)
	case r.URL.Path == "/v1/limits":
		reply(w, http.StatusOK, map[string][]string{"limits": {}})
	case r.URL.Path == "/v1/whoami":
		reply(w, http.StatusOK, map[string]string{"user": user, "client": "callosum", "token_id": "id-" + token, "scope": g.scope})
	case r.URL.Path == "/v1/upstreams":
		reply(w, http.StatusOK, map[string][]string{"upstreams": {user + "-upstream"}})
	case r.URL.Path == "/v1/info":
		reply(w, http.StatusOK, map[string]any{"models": []map[string]any{{"id": user + "-model"}, {"id": user + "-other", "thinking": []string{"off", "low"}}}})
	case r.URL.Path == "/v1/abort":
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/v1/stream":
		var body wire.StreamRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			reply(w, http.StatusBadRequest, wire.Error{Kind: "other", Message: "bad body"})
			return
		}
		s.mu.Lock()
		s.turns = append(s.turns, Turn{User: user, Upstream: body.Upstream, Model: body.Request.Model, Effort: body.Request.Thinking})
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintf(w, `{"stream":"s"}`+"\n"+`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"Hello %s."}],"stopReason":"stop"}}`+"\n", user)
	case r.Method == http.MethodDelete && keepsTokens:
		w.WriteHeader(http.StatusInternalServerError)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/tokens/"):
		s.mu.Lock()
		if "id-"+token == strings.TrimPrefix(r.URL.Path, "/v1/tokens/") {
			delete(s.tokens, token)
			s.discarded++
		}
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// inferenceRoute reports whether a token limited to inference may use path.
func inferenceRoute(path, token string) bool {
	switch path {
	case "/v1/upstreams", "/v1/info", "/v1/stream", "/v1/abort", "/v1/endrun", "/v1/preferences", "/v1/whoami", "/v1/tokens/id-" + token:
		return true
	}
	return strings.HasPrefix(path, "/v1/blobs/")
}

func (s *Server) startDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientID string `json:"client_id"`
		Label    string `json:"label"`
		Scope    string `json:"scope"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.ClientID != "callosum" || body.Label == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.unscoped && body.Scope != "" && body.Scope != "inference" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_scope"})
		return
	}
	s.n++
	code, page := fmt.Sprintf("BCDF-%04d", s.n), s.approval
	if page == "" {
		page = s.URL + "/oauth/device"
	}
	complete := s.complete
	if complete == "" {
		complete = page + "?user_code=" + code
	}
	answer := map[string]any{
		"device_code": fmt.Sprintf("device-secret-%d", s.n), "user_code": code,
		"verification_uri": page, "expires_in": 600, "interval": 1,
	}
	if s.unscoped {
		body.Scope = ""
	} else {
		answer["verification_uri_complete"] = complete
	}
	s.devices[fmt.Sprintf("device-secret-%d", s.n)] = &device{userCode: code, scope: body.Scope}
	reply(w, http.StatusOK, answer)
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GrantType  string `json:"grant_type"`
		DeviceCode string `json:"device_code"`
		ClientID   string `json:"client_id"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	d := s.devices[body.DeviceCode]
	refusal, token, user, scope := "", "", "", ""
	switch {
	case err != nil || d == nil || body.ClientID != "callosum" || body.GrantType != "urn:ietf:params:oauth:grant-type:device_code":
		refusal = "invalid_grant"
	case d.refusal != "":
		refusal = d.refusal
	case d.user == "":
		refusal = "authorization_pending"
	default:
		delete(s.devices, body.DeviceCode) // single use
		user, scope, token = d.user, d.scope, TokenPrefix+body.DeviceCode
		s.tokens[token] = grant{user: user, scope: scope}
	}
	hook := s.onIssue
	s.mu.Unlock()
	if refusal != "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": refusal, "error_description": "private diagnostic"})
		return
	}
	if hook != nil {
		hook()
	}
	issued := map[string]string{"access_token": token, "token_type": "Bearer", "token_id": "id-" + token, "user": user, "client": "callosum"}
	if scope != "" {
		issued["scope"] = scope
	}
	reply(w, http.StatusOK, issued)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client went away; the test observes that
}

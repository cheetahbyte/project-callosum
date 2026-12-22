// Package somatest is a loopback Soma server for tests: device sign-in, one
// account per user and scripted replies, as served by Soma d96eef20e169. It
// contacts nothing and issues made-up tokens.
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
// the models "USER-model" and "USER-other".
type Server struct {
	URL string
	tb  testing.TB

	mu        sync.Mutex
	n         int
	devices   map[string]*device // by device code
	tokens    map[string]string  // user by valid token
	turns     []Turn
	discarded int
	approval  string // overrides the approval page
	onIssue   func()
}

// Turn is one model request the server accepted.
type Turn struct{ User, Upstream, Model string }

type device struct {
	userCode, user, refusal string
}

// New starts a server that ends with the test.
func New(tb testing.TB) *Server {
	tb.Helper()
	s := &Server{tb: tb, devices: map[string]*device{}, tokens: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	tb.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Approve lets user approve the code.
func (s *Server) Approve(userCode, user string) { s.decide(userCode, device{user: user}) }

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
	for token, owner := range s.tokens {
		if owner == user {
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
	user := s.tokens[token]
	s.mu.Unlock()
	if user == "" {
		// Echo the credential, as a careless server might.
		reply(w, http.StatusUnauthorized, wire.Error{Kind: "auth", Status: http.StatusUnauthorized, Message: "unknown token " + token})
		return
	}
	switch {
	case r.URL.Path == "/v1/whoami":
		reply(w, http.StatusOK, map[string]string{"user": user})
	case r.URL.Path == "/v1/upstreams":
		reply(w, http.StatusOK, map[string][]string{"upstreams": {user + "-upstream"}})
	case r.URL.Path == "/v1/info":
		reply(w, http.StatusOK, map[string]any{"models": []map[string]string{{"id": user + "-model"}, {"id": user + "-other"}}})
	case r.URL.Path == "/v1/abort":
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/v1/stream":
		var body wire.StreamRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			reply(w, http.StatusBadRequest, wire.Error{Kind: "other", Message: "bad body"})
			return
		}
		s.mu.Lock()
		s.turns = append(s.turns, Turn{User: user, Upstream: body.Upstream, Model: body.Request.Model})
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = fmt.Fprintf(w, `{"stream":"s"}`+"\n"+`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"Hello %s."}],"stopReason":"stop"}}`+"\n", user)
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

func (s *Server) startDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientID string `json:"client_id"`
		Label    string `json:"label"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.ClientID != "callosum" || body.Label == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	code, page := fmt.Sprintf("BCDF-%04d", s.n), s.approval
	if page == "" {
		page = s.URL + "/oauth/device"
	}
	s.devices[fmt.Sprintf("device-secret-%d", s.n)] = &device{userCode: code}
	reply(w, http.StatusOK, map[string]any{
		"device_code": fmt.Sprintf("device-secret-%d", s.n), "user_code": code,
		"verification_uri": page, "expires_in": 600, "interval": 1,
	})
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
	refusal, token, user := "", "", ""
	switch {
	case err != nil || d == nil || body.ClientID != "callosum" || body.GrantType != "urn:ietf:params:oauth:grant-type:device_code":
		refusal = "invalid_grant"
	case d.refusal != "":
		refusal = d.refusal
	case d.user == "":
		refusal = "authorization_pending"
	default:
		delete(s.devices, body.DeviceCode) // single use
		user, token = d.user, TokenPrefix+body.DeviceCode
		s.tokens[token] = user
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
	reply(w, http.StatusOK, map[string]string{"access_token": token, "token_type": "Bearer", "token_id": "id-" + token, "user": user})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client went away; the test observes that
}

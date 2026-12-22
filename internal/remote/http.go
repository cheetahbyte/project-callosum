package remote

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// Refusal codes sent by Handler and WriteRefusal.
const (
	CodeUnauthenticated = "unauthenticated"
	CodeRevoked         = "revoked"
)

// refusal is the body of a refused request, in the shape hosted runs use
// for every error response.
type refusal struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Handler authenticates every request before next sees it. It answers the
// redemption of an invitation itself; that request never reaches next. A request
// without a valid "Authorization: Bearer" token, with a revoked one, or
// with a token anywhere in its URL is refused and never reaches next.
//
// next finds the client with PrincipalFrom. Its request context is
// cancelled with cause ErrRevoked when the credential is revoked, so a
// stream that follows the context ends. Authentication alone accepts
// nothing: next must call Accept before it acts.
func (r *Registry) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if tokenInURL(req.URL) {
			// Refused even when the header is valid, so that a client which
			// leaks its token into logs and proxies does not appear to work.
			writeRefusal(w, http.StatusBadRequest, CodeUnauthenticated,
				"send the credential in the Authorization header, never in the URL")
			return
		}
		if req.Method == http.MethodPost && req.URL.Path == redeemPath {
			r.handleRedeem(w, req)
			return
		}
		token, ok := bearer(req.Header.Get("Authorization"))
		if !ok {
			WriteRefusal(w, ErrUnauthenticated)
			return
		}
		ctx, release, err := r.attach(req.Context(), token)
		if err != nil {
			WriteRefusal(w, err)
			return
		}
		defer release()
		next.ServeHTTP(w, req.WithContext(ctx))
	})
}

// WriteRefusal writes the response for ErrUnauthenticated or ErrRevoked
// and reports whether err was one of them. The body never
// echoes what the client sent.
func WriteRefusal(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, ErrRevoked):
		writeRefusal(w, http.StatusUnauthorized, CodeRevoked, "this client's credential was revoked")
	case errors.Is(err, ErrUnauthenticated):
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeRefusal(w, http.StatusUnauthorized, CodeUnauthenticated, "a valid client credential is required")
	default:
		return false
	}
	return true
}

func writeRefusal(w http.ResponseWriter, status int, code, message string) {
	var body refusal
	body.Error.Code = code
	body.Error.Message = message
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client may have gone
}

// bearer extracts the token from an Authorization header value.
func bearer(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}

// tokenInURL reports whether any part of the URL carries a bearer token,
// raw or percent-encoded.
func tokenInURL(u *url.URL) bool {
	if strings.Contains(u.Path, tokenPrefix) || strings.Contains(u.RawQuery, tokenPrefix) {
		return true
	}
	// ParseQuery returns the pairs it could decode even when others are
	// malformed. Those are exactly the ones a handler can read.
	values, _ := url.ParseQuery(u.RawQuery)
	for key, list := range values {
		if strings.Contains(key, tokenPrefix) {
			return true
		}
		for _, value := range list {
			if strings.Contains(value, tokenPrefix) {
				return true
			}
		}
	}
	return false
}

package remote

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

const (
	CodeUnauthenticated = "unauthenticated"
	CodeRevoked         = "revoked"
)

type refusal struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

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
	_ = json.NewEncoder(w).Encode(body)
}

func bearer(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}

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

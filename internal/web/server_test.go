package web_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestBrowserBoundary(t *testing.T) {
	c := client.New("unused.sock")
	for _, addr := range []string{":0", "0.0.0.0:0", "[::]:0", "192.0.2.1:0", "localhost:0"} {
		if _, err := web.Listen(t.Context(), addr, token, c); err == nil {
			t.Fatalf("accepted non-literal-loopback address %q", addr)
		}
	}
	if _, err := web.Listen(t.Context(), "127.0.0.1:0", "too short", c); err == nil {
		t.Fatal("accepted an invalid token")
	}
	srv, err := web.Listen(t.Context(), "127.0.0.1:0", token, c)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer hc.CloseIdleConnections()
	for _, tc := range []struct {
		name, method, path, host, origin, bearer string
		status                                   int
	}{
		{name: "no page", method: "GET", path: "/", status: 404},
		{name: "no script", method: "GET", path: "/app.js", status: 404},
		{name: "no stylesheet", method: "GET", path: "/app.css", status: 404},
		{name: "host override", method: "GET", path: "/", host: "untrusted.invalid", status: 403},
		{name: "missing auth", method: "GET", path: "/api/conversations/id", status: 401},
		{name: "invalid auth", method: "GET", path: "/api/conversations/id", bearer: strings.Repeat("a", 64), status: 401},
		{name: "no token in URL", method: "GET", path: "/api/conversations/id?token=" + token, bearer: token, status: 400},
		{name: "list without auth", method: "GET", path: "/api/threads", status: 401},
		{name: "cross-origin list", method: "GET", path: "/api/threads", origin: "https://untrusted.invalid", bearer: token, status: 403},
		{name: "short conversation ID", method: "GET", path: "/api/threads/id", bearer: token, status: 400},
		{name: "stream without auth", method: "GET", path: "/api/runs/id/events", status: 401},
		{name: "cross-origin stream", method: "GET", path: "/api/runs/id/events", origin: "https://untrusted.invalid", bearer: token, status: 403},
		{name: "short run ID", method: "GET", path: "/api/runs/id/events", bearer: token, status: 400},
		{name: "different port", method: "POST", path: "/api/continue", origin: "http://127.0.0.1:1", bearer: token, status: 403},
		{name: "missing origin", method: "POST", path: "/api/continue", bearer: token, status: 403},
		{name: "opaque origin", method: "POST", path: "/api/continue", origin: "null", bearer: token, status: 403},
		{name: "cross-origin preflight", method: "OPTIONS", path: "/api/continue", origin: "https://untrusted.invalid", status: 403},
		{name: "cross-origin read", method: "GET", path: "/api/conversations/id", origin: "https://untrusted.invalid", bearer: token, status: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tc.method, srv.URL()+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.host != "" {
				req.Host = tc.host
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			resp, err := hc.Do(req)
			if err != nil {
				t.Fatal("request failed")
			}
			defer func() { _ = resp.Body.Close() }()
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if strings.Contains(string(data), token) || resp.Header.Get("Location") != "" || len(resp.Cookies()) != 0 {
				t.Error("response disclosed the token, redirects or sets an ambient credential")
			}
			if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Access-Control-Allow-Origin") != "" ||
				resp.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Error("missing browser protections")
			}
		})
	}
}

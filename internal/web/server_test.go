package web_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

func TestBrowserBoundary(t *testing.T) {
	c := client.New("unused.sock")
	for _, addr := range []string{":0", "0.0.0.0:0", "[::]:0", "192.0.2.1:0", "localhost:0"} {
		if _, err := web.Listen(t.Context(), web.Options{Address: addr, Source: c}); err == nil {
			t.Fatalf("accepted non-literal-loopback address %q", addr)
		}
	}
	page := t.TempDir()
	for name, text := range map[string]string{"index.html": "<title>Callosum</title>", "app.js": "1"} {
		if err := os.WriteFile(filepath.Join(page, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := web.Listen(t.Context(), web.Options{Address: "127.0.0.1:0", Source: c, Page: page})
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer hc.CloseIdleConnections()
	for _, tc := range []struct {
		name, method, path, host, origin string
		status                           int
	}{
		{name: "page", method: "GET", path: "/", status: 200},
		{name: "script", method: "GET", path: "/app.js", status: 200},
		{name: "missing file", method: "GET", path: "/other.js", status: 404},
		{name: "outside the page", method: "GET", path: "/../server_test.go", status: 404},
		{name: "info", method: "GET", path: "/api/info", status: 200},
		{name: "host override", method: "GET", path: "/", host: "untrusted.invalid", status: 403},
		{name: "query", method: "GET", path: "/api/conversations/id?a=b", status: 400},
		{name: "cross-origin list", method: "GET", path: "/api/threads", origin: "https://untrusted.invalid", status: 403},
		{name: "cross-origin assistants", method: "GET", path: "/api/assistants", origin: "https://untrusted.invalid", status: 403},
		{name: "assistant send without origin", method: "POST", path: "/api/assistants/" + strings.Repeat("a", 32) + "/chat", status: 403},
		{name: "short conversation ID", method: "GET", path: "/api/threads/id", status: 400},
		{name: "cross-origin stream", method: "GET", path: "/api/runs/id/events", origin: "https://untrusted.invalid", status: 403},
		{name: "short run ID", method: "GET", path: "/api/runs/id/events", status: 400},
		{name: "different port", method: "POST", path: "/api/continue", origin: "http://127.0.0.1:1", status: 403},
		{name: "missing origin", method: "POST", path: "/api/continue", status: 403},
		{name: "opaque origin", method: "POST", path: "/api/continue", origin: "null", status: 403},
		{name: "cross-origin preflight", method: "OPTIONS", path: "/api/continue", origin: "https://untrusted.invalid", status: 403},
		{name: "cross-origin read", method: "GET", path: "/api/conversations/id", origin: "https://untrusted.invalid", status: 403},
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
			resp, err := hc.Do(req)
			if err != nil {
				t.Fatal("request failed")
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != tc.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if resp.Header.Get("Location") != "" || len(resp.Cookies()) != 0 {
				t.Error("response redirects or sets an ambient credential")
			}
			if tc.status != http.StatusNotFound && resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Access-Control-Allow-Origin") != "" ||
				resp.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Error("missing browser protections")
			}
		})
	}
}

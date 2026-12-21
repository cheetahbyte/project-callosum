// Package web adapts a hosted client to a local browser. It does not own runs.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
)

//go:embed assets/*
var assets embed.FS

const policy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Server is one foreground browser adapter. Closing it does not stop the host.
type Server struct {
	http   *http.Server
	origin string
	done   chan struct{}
	err    error // published by closing done
}

// Listen starts an HTTP adapter on a literal loopback IP and port (0 selects
// a free port). The token is 32 random bytes encoded as hex. The caller owns
// the token and the hosted client. Canceling ctx closes the adapter, not its runs.
func Listen(ctx context.Context, address, token string, c *client.Client) (*Server, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return nil, errors.New("browser address must be a literal loopback IP and port")
	}
	if _, decodeErr := hex.DecodeString(token); len(token) != 64 || decodeErr != nil {
		return nil, errors.New("browser token must encode 32 random bytes as hex")
	}
	if c == nil {
		return nil, errors.New("browser adapter requires a hosted client")
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr.String())
	if err != nil {
		return nil, err
	}
	authority := ln.Addr().String()
	origin := "http://" + authority
	a := adapter{client: c, authority: authority, origin: origin, token: token}
	s := &Server{origin: origin, done: make(chan struct{}), http: &http.Server{
		Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10,
		ErrorLog: log.New(io.Discard, "", 0), // Never log headers, URLs or panic payloads.
	}}
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	go func() {
		defer close(s.done)
		defer stop()
		if err := s.http.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			s.err = err
		}
	}()
	return s, nil
}

// URL returns the only origin and Host the adapter accepts.
func (s *Server) URL() string { return s.origin }

// Close stops the listener and browser connections, without canceling work.
func (s *Server) Close() error { return s.http.Close() }

// Wait waits for the listener to stop. Normal closure returns nil.
func (s *Server) Wait() error { <-s.done; return s.err }

type adapter struct {
	client                   *client.Client
	authority, origin, token string
}

func (a adapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !a.allowedOrigin(r) {
		problem(w, http.StatusForbidden, "forbidden", "Use the exact local browser address.")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "invalid_request", "Query parameters are not accepted.")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		header := r.Header.Values("Authorization")
		if len(header) != 1 || !strings.HasPrefix(header[0], "Bearer ") ||
			subtle.ConstantTimeCompare([]byte(header[0][len("Bearer "):]), []byte(a.token)) != 1 {
			problem(w, http.StatusUnauthorized, "unauthenticated", "Enter the browser token.")
			return
		}
		a.api(w, r)
		return
	}
	serveAsset(w, r)
}

func (a adapter) allowedOrigin(r *http.Request) bool {
	if r.Host != a.authority || r.URL.IsAbs() {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 1 {
		return origins[0] == a.origin
	}
	return len(origins) == 0 && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

func serveAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	var file, media string
	switch r.URL.Path {
	case "/":
		file, media = "index.html", "text/html; charset=utf-8"
	case "/app.js":
		file, media = "app.js", "text/javascript; charset=utf-8"
	case "/app.css":
		file, media = "app.css", "text/css; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	b, err := assets.ReadFile("assets/" + file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media)
	_, _ = w.Write(b)
}

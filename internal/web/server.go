package web

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	callosum "github.com/cheetahbyte/project-callosum"
	"github.com/cheetahbyte/project-callosum/internal/update"
)

const policy = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data: blob:; font-src 'self' data:; worker-src 'self' blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

type Server struct {
	http   *http.Server
	origin string
	done   chan struct{}
	err    error // published by closing done
}

type Info struct {
	Version         string    `json:"version"`
	Revision        string    `json:"revision,omitempty"`
	LatestVersion   string    `json:"latest_version,omitempty"`
	ReleaseURL      string    `json:"release_url,omitempty"`
	UpdateAvailable bool      `json:"update_available,omitempty"`
	UpdatePending   bool      `json:"update_pending,omitempty"`
	PID             int       `json:"pid"`
	DataDir         string    `json:"data_dir"`
	Started         time.Time `json:"started"`
}

type Options struct {
	Address       string
	DataDir       string
	Page          string
	Source        Source
	Launch        Launch
	UpdateChecker *update.Checker
	OnRestart     func()
}

func Listen(ctx context.Context, opts Options) (*Server, error) {
	addr, err := netip.ParseAddrPort(opts.Address)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return nil, errors.New("API address must be a literal loopback IP and port")
	}
	if opts.Source == nil {
		opts.Source = Local(opts.DataDir, opts.Launch)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr.String())
	if err != nil {
		return nil, err
	}
	authority := ln.Addr().String()
	origin := "http://" + authority
	a := adapter{
		source: opts.Source, authority: authority, origin: origin,
		info:      Info{Version: callosum.Version(), Revision: callosum.Revision(), PID: os.Getpid(), DataDir: opts.DataDir, Started: time.Now()},
		updates:   opts.UpdateChecker,
		onRestart: opts.OnRestart,
	}
	if opts.Page != "" {
		a.page = http.FileServer(http.Dir(opts.Page))
	}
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

func (s *Server) URL() string { return s.origin }

func (s *Server) Close() error { return s.http.Close() }

func (s *Server) Wait() error { <-s.done; return s.err }

type adapter struct {
	source            Source
	authority, origin string
	info              Info
	updates           *update.Checker
	onRestart         func()
	page              http.Handler
}

func (a adapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !a.allowedOrigin(r) {
		problem(w, http.StatusForbidden, "forbidden", "Use the exact local API address.")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		problem(w, http.StatusBadRequest, "invalid_request", "Query parameters are not accepted.")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		a.api(w, r)
		return
	}
	if a.page == nil || r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	a.page.ServeHTTP(w, r)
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

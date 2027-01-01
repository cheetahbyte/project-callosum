package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

var (
	errRetired = errors.New("the server was removed or closed")
	errOff     = errors.New("the server is turned off for this session")
)

const (
	connectTimeout = 60 * time.Second
	callTimeout    = 5 * time.Minute
)

type connectionState uint8

const (
	connectionDisconnected connectionState = iota
	connectionConnecting
	connectionReady
)

type discoveryState uint8

const (
	discoveryUnlisted discoveryState = iota
	discoveryListing
	discoveryListed
)

// server is one configured server, connected on first use.
type server struct {
	cfg  ServerConfig
	root string
	auth func(ServerConfig) Authorizer

	// session marks a server from NewSession, which owns token for its life.
	session      bool
	token        string
	unauthorized func(server string)

	mu    sync.Mutex
	tools []ToolInfo

	// state is what Snapshot reads. It has its own lock because mu is held
	// while a connection is being made, and a report must not wait for that.
	state      sync.Mutex
	connection connectionState
	discovery  discoveryState
	client     *Client
	names      []string
	lastErr    error
	retired    bool // closed for good; never connects again
	off        bool // turned off for this session; connects again once on
	changed    func()
}

// rejected tells the owner of a session server that it refused its token.
func (s *server) rejected(err error) {
	var ae *AuthError
	if s.unauthorized != nil && errors.As(err, &ae) {
		s.unauthorized(s.cfg.Name)
	}
}

// record stores the outcome of a connection attempt or of listing, and tells
// the owner when what a report shows has changed.
func (s *server) record(update func()) {
	s.state.Lock()
	update()
	s.state.Unlock()
	if s.changed != nil {
		s.changed()
	}
}

func (s *server) connectionChanged(state connectionState, client *Client, err error) {
	s.record(func() {
		s.connection, s.client = state, client
		if state == connectionReady {
			s.lastErr = nil
		} else if err != nil && !errors.Is(err, context.Canceled) {
			s.lastErr = err
		}
	})
	s.rejected(err)
}

func (s *server) listingFailed(err error) {
	s.record(func() {
		s.discovery = discoveryUnlisted
		if !errors.Is(err, context.Canceled) {
			s.lastErr = err
		}
	})
	s.rejected(err)
}

func (s *server) connectedNow() bool {
	return s.connection == connectionReady && !s.client.Dead()
}

// connected returns the live client, connecting when there is none or the
// process behind it has exited. The caller holds s.mu.
func (s *server) connected(ctx context.Context, cwd string) (*Client, error) {
	s.state.Lock()
	client := s.client
	ready := s.connectedNow()
	retired, off := s.retired, s.off
	s.state.Unlock()
	if retired {
		return nil, errRetired
	}
	if off {
		return nil, errOff
	}
	if ready {
		return client, nil
	}
	if client != nil {
		client.Close()
	}
	s.connectionChanged(connectionConnecting, nil, nil)
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	var c conn
	if s.cfg.Stdio() {
		sc, err := startStdio(s.cfg, cwd)
		if err != nil {
			s.connectionChanged(connectionDisconnected, nil, err)
			return nil, err
		}
		c = sc
	} else {
		var a Authorizer
		if s.auth != nil {
			a = s.auth(s.cfg)
		}
		hc := newHTTP(s.cfg, a)
		if s.session {
			hc.client.CheckRedirect = refuseRedirects
		}
		c = hc
	}
	cl, err := connect(ctx, c, false)
	if err != nil {
		s.connectionChanged(connectionDisconnected, nil, err)
		return nil, err
	}
	s.state.Lock()
	off = s.off
	s.state.Unlock()
	if off {
		// Turned off while connecting.
		cl.Close()
		s.connectionChanged(connectionDisconnected, nil, nil)
		return nil, errOff
	}
	s.connectionChanged(connectionReady, cl, nil)
	return cl, nil
}

// list returns the server's tools, cached for the session after the first success.
func (s *server) list(ctx context.Context, cwd string) ([]ToolInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Lock()
	listed := s.discovery == discoveryListed
	s.state.Unlock()
	if listed {
		return s.tools, nil
	}
	cl, err := s.connected(ctx, cwd)
	if err != nil {
		return nil, err
	}
	s.record(func() { s.discovery = discoveryListing })
	lctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	tools, err := cl.ListTools(lctx)
	if err != nil {
		s.listingFailed(err)
		return nil, err
	}
	s.tools = tools
	if !s.session {
		_ = WriteToolCache(s.root, s.cfg.Name, tools)
	}
	s.record(func() {
		s.discovery, s.lastErr = discoveryListed, nil
		s.names = make([]string, len(tools))
		for i, t := range tools {
			s.names[i] = t.Name
		}
	})
	return tools, nil
}

func (s *server) call(ctx context.Context, cwd, name string, args json.RawMessage) (CallResult, error) {
	s.mu.Lock()
	cl, err := s.connected(ctx, cwd)
	s.mu.Unlock()
	if err != nil {
		return CallResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := cl.CallTool(cctx, name, args)
	if s.isRetired() {
		// Retired during the call: its result belongs to a replaced generation.
		return CallResult{}, errRetired
	}
	if s.session {
		s.callAuth(err)
	}
	return res, err
}

// callAuth keeps a session server's authorization state current after a
// call: a 401 is recorded and reported, and a success clears it.
func (s *server) callAuth(err error) {
	var ae *AuthError
	now := errors.As(err, &ae)
	s.state.Lock()
	was := errors.As(s.lastErr, &ae)
	s.state.Unlock()
	switch {
	case now:
		s.record(func() { s.lastErr = err })
		s.rejected(err)
	case was && err == nil:
		s.record(func() { s.lastErr = nil })
	}
}

// retire marks the server closed for good at once: it is not connected
// again, and a call through a handle resolved earlier fails.
func (s *server) retire() {
	s.state.Lock()
	s.retired = true
	s.state.Unlock()
}

func (s *server) isRetired() bool {
	s.state.Lock()
	defer s.state.Unlock()
	return s.retired
}

// close retires the server and closes its connection, after a connection
// attempt in progress ends.
func (s *server) close() {
	s.retire()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Lock()
	client := s.client
	s.connection, s.client = connectionDisconnected, nil
	s.state.Unlock()
	if client != nil {
		client.Close()
	}
}

// drop closes the connection without retiring the server, so that it
// connects again on next use, and records off. It does not wait for a
// connection attempt in progress, which checks off when it ends.
func (s *server) drop(off bool) {
	s.state.Lock()
	client := s.client
	s.off, s.connection, s.client = off, connectionDisconnected, nil
	// A reconnect must discover the new server's tools, not reuse the list
	// from the connection we just closed.
	s.discovery, s.names = discoveryUnlisted, nil
	if off {
		s.lastErr = nil
	}
	s.state.Unlock()
	if client != nil {
		client.Close()
	}
	if s.changed != nil {
		s.changed()
	}
}

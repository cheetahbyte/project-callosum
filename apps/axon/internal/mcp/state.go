package mcp

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// Auth says what a server has to sign in with.
type Auth string

// These values describe how an MCP server is authenticated and whether credentials are available.
const (
	AuthNone       Auth = ""                      // stdio: no sign-in
	AuthMissing    Auth = "no stored credentials" // HTTP, nothing in mcp-auth.json
	AuthStored     Auth = "credentials stored"
	AuthHeader     Auth = "authorization header" // mcp.json sets Authorization; OAuth is not used
	AuthUnreadable Auth = "credentials unreadable"
)

// ServerState is what a report shows of one configured server.
type ServerState struct {
	Name      string
	Transport string // "http" or "stdio"
	Target    string // the URL, or the command
	Enabled   bool
	Off       bool // enabled in the configuration, turned off for this session
	Auth      Auth
	AuthErr   error // why the credentials are unreadable
	Connected bool
	Listed    bool     // Tools is the server's complete tool list
	Tools     []string // names, in the order the server gave them
	Err       error    // the last connection or listing error; nil after a success
	NeedsAuth bool     // Err is an HTTP 401

	Exposure   Exposure         // the server's default exposure
	ByExposure map[Exposure]int // tools per exposure; connected servers with a tool list only
}

func (s *server) snapshot() ServerState {
	s.state.Lock()
	defer s.state.Unlock()
	st := ServerState{
		Name:      s.cfg.Name,
		Transport: transportOf(s.cfg),
		Target:    s.cfg.URL,
		Enabled:   !s.off,
		Off:       s.off,
		Connected: s.connectedNow(),
		Listed:    s.discovery == discoveryListed,
		Tools:     append([]string(nil), s.names...),
		Err:       s.lastErr,
	}
	if s.cfg.Stdio() {
		st.Target = s.cfg.Command
	}
	var ae *AuthError
	st.NeedsAuth = errors.As(s.lastErr, &ae)
	return st
}

func transportOf(c ServerConfig) string {
	if c.Stdio() {
		return "stdio"
	}
	return "http"
}

// AuthOf says what the HTTP server c signs in with: the Authorization header
// of mcp.json, the credentials stored under root, or nothing.
func AuthOf(root string, c ServerConfig) (Auth, error) {
	switch {
	case c.Stdio():
		return AuthNone, nil
	case HasAuthorizationHeader(c):
		return AuthHeader, nil
	}
	_, ok, err := LoadCredentials(root, c.Name, c.URL)
	switch {
	case err != nil:
		return AuthUnreadable, err
	case ok:
		return AuthStored, nil
	}
	return AuthMissing, nil
}

// Snapshot is the state of every configured server, the disabled ones too,
// sorted by name. It does not wait for a connection that is being made, and
// may be called while tool calls run.
func (t *Tool) Snapshot() []ServerState {
	if t == nil {
		return nil
	}
	var out []ServerState
	for _, s := range t.allServers() {
		st := s.snapshot()
		if s.session {
			st.Auth = AuthClient
		} else {
			st.Auth, st.AuthErr = AuthOf(t.root, s.cfg)
		}
		st.Exposure = s.cfg.Exposure
		if st.Connected && st.Listed {
			st.ByExposure = map[Exposure]int{}
			for _, n := range st.Tools {
				st.ByExposure[t.exposureOf(s, n)]++
			}
		}
		out = append(out, st)
	}
	for _, c := range t.disabled {
		st := ServerState{Name: c.Name, Transport: transportOf(c), Target: c.URL, Exposure: c.Exposure}
		if c.Stdio() {
			st.Target = c.Command
		}
		st.Auth, st.AuthErr = AuthOf(t.root, c)
		out = append(out, st)
	}
	sortStates(out)
	return out
}

// Counts returns how many enabled servers are connected and how many are
// enabled. It reads no file.
func (t *Tool) Counts() (connected, enabled int) {
	if t == nil {
		return 0, 0
	}
	servers := t.serverList()
	for _, s := range servers {
		s.state.Lock()
		if s.connectedNow() {
			connected++
		}
		s.state.Unlock()
	}
	return connected, len(servers)
}

// Connect connects the enabled server called name, or every enabled server
// when name is empty, and reads its tool list, at once and in parallel. It
// returns when all are done or ctx ends. Failures are kept as each server's
// last error, which Snapshot returns. It reports false when no enabled
// server has that name.
func (t *Tool) Connect(ctx context.Context, cwd, name string) bool {
	targets := t.serverList()
	if name != "" {
		t.mu.Lock()
		s, ok := t.byName[name]
		t.mu.Unlock()
		if !ok {
			return false
		}
		targets = []*server{s}
	}
	var wg sync.WaitGroup
	for _, s := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.mu.Lock()
			_, err := s.connected(ctx, cwd)
			s.mu.Unlock()
			if err == nil {
				_, _ = s.list(ctx, cwd)
			}
		}()
	}
	wg.Wait()
	return true
}

func sortStates(s []ServerState) {
	sort.Slice(s, func(i, j int) bool { return s[i].Name < s[j].Name })
}

// SetOff turns the enabled server called name off for this session, closing
// its connection, or on again. Scripts do not reach a server that is off. It
// reports false when no enabled server has that name.
func (t *Tool) SetOff(name string, off bool) bool {
	t.mu.Lock()
	s, ok := t.byName[name]
	t.mu.Unlock()
	if ok {
		s.drop(off)
	}
	return ok
}

// Reconnect closes the connection of the enabled server called name, then
// connects it again and reads its tool list, as Connect does. A server that
// is off stays off. It reports false when no enabled server has that name.
func (t *Tool) Reconnect(ctx context.Context, cwd, name string) bool {
	t.mu.Lock()
	s, ok := t.byName[name]
	t.mu.Unlock()
	if !ok {
		return false
	}
	s.state.Lock()
	off := s.off
	s.state.Unlock()
	if off {
		return true
	}
	s.drop(false)
	return t.Connect(ctx, cwd, name)
}

package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Descriptor is one Streamable HTTP server a session owns, with the access
// token its client obtained. The token stays in memory, is sent only to URL
// (redirects are refused), and is fixed for the server's life: the three
// fields together are one identity, and a different token is another user.
type Descriptor struct {
	Name  string
	URL   string
	Token string
}

// AuthClient marks a server whose token the client supplies.
const AuthClient Auth = "token from the client"

// staticAuth is the fixed token of one session server: no file, no
// refresh, no browser. A new token makes a new server.
type staticAuth string

func (a staticAuth) Token(context.Context) (string, error) { return string(a), nil }

func (a staticAuth) Refresh(context.Context, string) (string, bool, error) { return "", false, nil }

// refuseRedirects keeps a token from following a redirect to another origin.
func refuseRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// NewSession returns the servers ds, held in memory: no configuration, token
// or tool cache is read or written. changed is as for New. unauthorized,
// when set, is called with the server's name whenever it rejects its token,
// on the goroutine that saw it, and must not block.
func NewSession(ds []Descriptor, changed func(), unauthorized func(server string)) (*Tool, error) {
	t := &Tool{session: true, changed: changed, unauthorized: unauthorized,
		byName: map[string]*server{}, listed: map[string][]entry{}, byMapped: map[string]entry{}}
	if err := t.SetServers(ds); err != nil {
		return nil, err
	}
	return t, nil
}

// SetServers replaces the servers of a session. A server whose name, URL and
// token all stay keeps its connection and tool list. Every other server is
// retired for good: its connection is closed, its tools are withdrawn, and a
// call through a handle resolved before fails without touching the network.
// A changed token may belong to another user, so its server connects and
// lists anew on first use; no session ID, tool list or call is carried over.
func (t *Tool) SetServers(ds []Descriptor) error {
	if !t.session {
		return errors.New("the MCP servers come from mcp.json")
	}
	if err := validate(ds); err != nil {
		return err
	}
	t.mu.Lock()
	old := t.byName
	servers := make([]*server, 0, len(ds))
	byName := make(map[string]*server, len(ds))
	for _, d := range ds {
		s := old[d.Name]
		if s == nil || s.cfg.URL != d.URL || s.token != d.Token {
			s = t.sessionServer(d)
		}
		servers = append(servers, s)
		byName[d.Name] = s
	}
	var retired []*server
	for name, s := range old {
		if byName[name] == s {
			continue
		}
		s.retire() // before any caller can see the new set
		retired = append(retired, s)
		delete(t.listed, name)
		for m, e := range t.byMapped {
			if e.srv == s {
				delete(t.byMapped, m)
			}
		}
	}
	t.servers, t.byName = servers, byName
	t.mu.Unlock()
	// Closing waits for a connection attempt in progress, which the caller,
	// such as an RPC dispatcher, must not wait for; Close waits for it.
	for _, s := range retired {
		t.closing.Add(1)
		go func() {
			defer t.closing.Done()
			s.close()
		}()
	}
	return nil
}

func (t *Tool) sessionServer(d Descriptor) *server {
	return &server{
		cfg:          ServerConfig{Name: d.Name, URL: d.URL, Exposure: Codemode},
		auth:         func(ServerConfig) Authorizer { return staticAuth(d.Token) },
		session:      true,
		token:        d.Token,
		changed:      t.changed,
		unauthorized: t.unauthorized,
	}
}

// validate checks descriptors without putting a token or URL credentials
// into an error.
func validate(ds []Descriptor) error {
	seen := map[string]string{}
	for _, d := range ds {
		if d.Name == "" {
			return errors.New("an MCP server needs a name")
		}
		if prev, dup := seen[sanitizeName(d.Name)]; dup {
			return fmt.Errorf("MCP servers %q and %q have the same tool prefix", prev, d.Name)
		}
		seen[sanitizeName(d.Name)] = d.Name
		u, err := url.Parse(d.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return fmt.Errorf("MCP server %q needs an http or https URL without credentials", d.Name)
		}
		if strings.ContainsAny(d.Token, "\r\n") {
			return fmt.Errorf("MCP server %q: the token holds a line break", d.Name)
		}
	}
	return nil
}

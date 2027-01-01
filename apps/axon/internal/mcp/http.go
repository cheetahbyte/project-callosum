package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Authorizer supplies the OAuth bearer token of an HTTP server.
type Authorizer interface {
	// Token returns a token that is not expired, or "" when none is stored.
	Token(ctx context.Context) (string, error)
	// Refresh replaces the token after a 401; ok is false when it cannot.
	Refresh(ctx context.Context, rejected string) (token string, ok bool, err error)
}

type httpConn struct {
	url     string
	headers map[string]string
	auth    Authorizer
	client  *http.Client

	mu      sync.Mutex
	session string
	version string
	nextID  int64
	closed  bool // after close no request is sent, so a session ID is never reused
}

func newHTTP(cfg ServerConfig, auth Authorizer) *httpConn {
	c := &httpConn{url: cfg.URL, headers: cfg.Headers, client: &http.Client{}}
	if !hasHeader(cfg.Headers, "Authorization") {
		c.auth = auth
	}
	return c
}

func hasHeader(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func (c *httpConn) setVersion(v string) {
	c.mu.Lock()
	c.version = v
	c.mu.Unlock()
}

func (c *httpConn) dead() bool { return false }

func (c *httpConn) newRequest(ctx context.Context, method string, body []byte, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	c.mu.Lock()
	if c.version != "" {
		req.Header.Set("MCP-Protocol-Version", c.version)
	}
	if c.session != "" {
		req.Header.Set("MCP-Session-Id", c.session)
	}
	c.mu.Unlock()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

// post sends one message. A 401 is retried once with a refreshed token.
func (c *httpConn) post(ctx context.Context, body []byte, initialize bool) (*http.Response, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return nil, errRetired
	}
	token := ""
	if c.auth != nil {
		t, err := c.auth.Token(ctx)
		if err != nil {
			return nil, err
		}
		token = t
	}
	for attempt := 0; ; attempt++ {
		req, err := c.newRequest(ctx, http.MethodPost, body, token)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			challenge := resp.Header.Get("WWW-Authenticate")
			_ = resp.Body.Close()
			if c.auth != nil && attempt == 0 {
				fresh, ok, err := c.auth.Refresh(ctx, token)
				if err != nil {
					return nil, err
				}
				if ok {
					token = fresh
					continue
				}
			}
			return nil, &AuthError{WWWAuthenticate: challenge}
		case resp.StatusCode == http.StatusNotFound && !initialize && c.hasSession():
			_ = resp.Body.Close()
			c.mu.Lock()
			c.session = ""
			c.mu.Unlock()
			return nil, errSessionExpired
		case resp.StatusCode >= 300:
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
			_ = resp.Body.Close()
			return nil, fmt.Errorf("the server answered HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
		}
		return resp, nil
	}
}

func (c *httpConn) hasSession() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session != ""
}

func (c *httpConn) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	idRaw, _ := json.Marshal(id)
	body, err := marshalRequest(idRaw, method, params)
	if err != nil {
		return nil, err
	}
	resp, err := c.post(ctx, body, method == "initialize")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if s := resp.Header.Get("MCP-Session-Id"); s != "" && method == "initialize" {
		c.mu.Lock()
		c.session = s
		c.mu.Unlock()
	}
	mt := resp.Header.Get("Content-Type")
	if i := strings.IndexByte(mt, ';'); i >= 0 {
		mt = mt[:i]
	}
	switch strings.ToLower(strings.TrimSpace(mt)) {
	case "text/event-stream":
		return c.readStream(ctx, resp.Body, idRaw)
	case "application/json":
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		return c.pick(ctx, data, idRaw)
	}
	return nil, fmt.Errorf("the server answered with content type %q", mt)
}

// pick finds the response to id in one JSON body: a message or a batch.
func (c *httpConn) pick(ctx context.Context, data []byte, id json.RawMessage) (json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	var msgs []rpcMsg
	if bytes.HasPrefix(data, []byte("[")) {
		if err := json.Unmarshal(data, &msgs); err != nil {
			return nil, fmt.Errorf("invalid response: %w", err)
		}
	} else {
		var m rpcMsg
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("invalid response: %w", err)
		}
		msgs = []rpcMsg{m}
	}
	for _, m := range msgs {
		if res, done, err := c.handle(ctx, m, id); done {
			return res, err
		}
	}
	return nil, errors.New("the response held no reply to the request")
}

// handle answers requests of the server and reports whether m is the reply to id.
func (c *httpConn) handle(ctx context.Context, m rpcMsg, id json.RawMessage) (json.RawMessage, bool, error) {
	if m.Method != "" {
		if len(m.ID) > 0 {
			if resp, err := c.post(ctx, serverReply(m, nil), false); err == nil {
				_ = resp.Body.Close()
			}
		}
		return nil, false, nil
	}
	if !bytes.Equal(bytes.TrimSpace(m.ID), id) {
		return nil, false, nil
	}
	if m.Error != nil {
		return nil, true, m.Error
	}
	return m.Result, true, nil
}

func (c *httpConn) readStream(ctx context.Context, r io.Reader, id json.RawMessage) (json.RawMessage, error) {
	br := bufio.NewReader(r)
	var data []string
	flush := func() (json.RawMessage, bool, error) {
		if len(data) == 0 {
			return nil, false, nil
		}
		payload := strings.Join(data, "\n")
		data = nil
		var m rpcMsg
		if json.Unmarshal([]byte(payload), &m) != nil {
			return nil, false, nil
		}
		return c.handle(ctx, m, id)
	}
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if res, done, herr := flush(); done {
				return res, herr
			}
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		if err != nil {
			if res, done, herr := flush(); done {
				return res, herr
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("the response stream ended before the reply")
		}
	}
}

func (c *httpConn) notify(ctx context.Context, method string, params any) error {
	body, err := marshalRequest(nil, method, params)
	if err != nil {
		return err
	}
	resp, err := c.post(ctx, body, method == "notifications/initialized")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

// close ends the session as the specification suggests; failure is ignored.
// A short bound keeps shutdown responsive when a remote server is slow.
func (c *httpConn) close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	if !c.hasSession() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	token := ""
	if c.auth != nil {
		token, _ = c.auth.Token(ctx)
	}
	req, err := c.newRequest(ctx, http.MethodDelete, nil, token)
	if err != nil {
		return
	}
	if resp, err := c.client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// HasAuthorizationHeader reports whether mcp.json gives the server its own
// Authorization header, which replaces OAuth.
func HasAuthorizationHeader(s ServerConfig) bool { return hasHeader(s.Headers, "Authorization") }

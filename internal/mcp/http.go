package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"
)

const (
	maxStreamBytes    = 8 << 20
	maxHeaderBytes    = 64 << 10
	maxSessionIDBytes = 1024
)

var (
	errStreamEnded = errors.New("closed the stream before answering")
	errLost        = errors.New("lost the connection before answering")
	errStreamLarge = fmt.Errorf("sent more than %d bytes instead of answering", maxStreamBytes)
)

// httpConn speaks Streamable HTTP, revision 2025-06-18, without the optional
// GET stream or resumption.
type httpConn struct {
	url       string
	headers   http.Header
	client    *http.Client
	transport *http.Transport
	session   string
	version   string
	signIn    *axonSignIn
	token     string
}

func newHTTPConn(def Definition) *httpConn {
	transport := &http.Transport{
		Proxy:                  http.ProxyFromEnvironment,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    10 * time.Second,
		IdleConnTimeout:        90 * time.Second,
		MaxResponseHeaderBytes: maxHeaderBytes,
	}
	return &httpConn{
		url: def.URL, headers: def.Headers, signIn: def.signIn, transport: transport,
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (h *httpConn) send(ctx context.Context, method string, body []byte) (*http.Response, error) {
	var connected atomic.Bool
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(traced, method, h.url, bytes.NewReader(body))
	if err != nil {
		return nil, &notRunError{reason: "has an address that cannot be requested"}
	}
	req.Header = h.headers.Clone()
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "callosum")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.session != "" {
		req.Header.Set("Mcp-Session-Id", h.session)
	}
	if h.version != "" {
		req.Header.Set("MCP-Protocol-Version", h.version)
	}
	resp, err := h.client.Do(req)
	if err == nil {
		return resp, nil
	}
	if connected.Load() {
		return nil, errLost
	}
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, &notRunError{reason: "did not answer in time"}
	case ctx.Err() != nil:
		return nil, errNotSent
	case errors.As(err, &certificate):
		return nil, &notRunError{reason: "has a certificate that could not be verified"}
	}
	return nil, &notRunError{reason: "could not be reached"}
}

func (h *httpConn) post(ctx context.Context, msg []byte) (*http.Response, error) {
	if h.signIn == nil {
		return h.send(ctx, http.MethodPost, msg)
	}
	token, err := h.signIn.token(ctx)
	if err != nil {
		return nil, err
	}
	h.token = token
	resp, err := h.send(ctx, http.MethodPost, msg)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	_ = resp.Body.Close()
	if token == "" {
		return nil, errSignInNeeded
	}
	if h.token, err = h.signIn.renew(ctx, token); err != nil {
		return nil, err
	}
	return h.send(ctx, http.MethodPost, msg)
}

func (h *httpConn) refusal(status int) error {
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		refused := &notRunError{reason: "needs a sign-in or a valid token"}
		switch {
		case h.signIn == nil && len(h.headers) > 0:
			refused.probe = ProbeHeaderRejected
		case status == http.StatusUnauthorized:
			refused.probe = ProbeLoginRequired
		}
		return refused
	case status == http.StatusNotFound && h.session != "":
		h.session = ""
		return &notRunError{reason: "ended the session", sessionEnded: true}
	case status == http.StatusNotFound:
		return &notRunError{reason: "was not found at its address"}
	case status == http.StatusMethodNotAllowed:
		return &notRunError{reason: "does not accept requests at its address"}
	case status >= 300 && status < 400:
		return errors.New("answered with a redirect, which is not followed")
	}
	return fmt.Errorf("answered with HTTP status %d", status)
}

func (h *httpConn) exchange(ctx context.Context, msg []byte) (func() ([]byte, error), func(), error) {
	resp, err := h.post(ctx, msg) //nolint:bodyclose // done closes it, on every path
	if err != nil {
		return nil, nil, err
	}
	done := func() { _ = resp.Body.Close() }
	fail := func(err error) (func() ([]byte, error), func(), error) {
		done()
		return nil, nil, err
	}
	if err = h.refusal(resp.StatusCode); err != nil {
		return fail(err)
	}
	if resp.StatusCode != http.StatusOK {
		return fail(errProtocol)
	}
	if id := resp.Header.Get("Mcp-Session-Id"); h.version == "" && id != "" {
		if len(id) > maxSessionIDBytes || strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
			return fail(errProtocol)
		}
		h.session = id
	}
	kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch {
	case err == nil && kind == "application/json":
		return oneMessage(resp.Body), done, nil
	case err == nil && kind == "text/event-stream":
		return newEventStream(resp.Body).next, done, nil
	}
	return fail(errProtocol)
}

func oneMessage(body io.Reader) func() ([]byte, error) {
	read := false
	return func() ([]byte, error) {
		if read {
			return nil, errStreamEnded
		}
		read = true
		msg, err := io.ReadAll(io.LimitReader(body, maxMessageBytes+1))
		switch {
		case len(msg) > maxMessageBytes:
			return nil, errTooLarge
		case err != nil:
			return nil, errLost
		}
		return bytes.TrimSpace(msg), nil
	}
}

type eventStream struct {
	reader *bufio.Reader
	read   int
	skipLF bool
}

func newEventStream(body io.Reader) *eventStream {
	return &eventStream{reader: bufio.NewReader(body)}
}

func (s *eventStream) line() ([]byte, error) {
	var line []byte
	for {
		b, err := s.reader.ReadByte()
		if errors.Is(err, io.EOF) {
			return nil, errStreamEnded
		} else if err != nil {
			return nil, errLost
		}
		if s.read++; s.read > maxStreamBytes {
			return nil, errStreamLarge
		}
		skip := s.skipLF && b == '\n'
		s.skipLF = b == '\r'
		switch {
		case skip:
		case b == '\r', b == '\n':
			return line, nil
		case len(line) > maxMessageBytes:
			return nil, errTooLarge
		default:
			line = append(line, b)
		}
	}
}

func (s *eventStream) next() ([]byte, error) {
	var data []byte
	kind, started := "", false
	for {
		line, err := s.line()
		if err != nil {
			return nil, err
		}
		if len(line) == 0 {
			if kind != "" && kind != "message" {
				return nil, nil
			}
			return bytes.TrimSpace(data), nil
		}
		field, value, _ := strings.Cut(string(line), ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			kind = value
		case "data":
			if started {
				data = append(data, '\n')
			}
			started = true
			if len(data)+len(value) > maxMessageBytes {
				return nil, errTooLarge
			}
			data = append(data, value...)
		}
	}
}

func (h *httpConn) notify(ctx context.Context, msg []byte) error {
	resp, err := h.post(ctx, msg)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return h.refusal(resp.StatusCode)
}

// reply answers a server request; a server that refuses the answer still
// owes the response to the request in flight.
func (h *httpConn) reply(ctx context.Context, msg []byte) error {
	_ = h.notify(ctx, msg)
	return nil
}

func (h *httpConn) negotiated(version string) { h.version = version }

func (h *httpConn) close(bool) {
	if h.session != "" {
		ctx, cancel := context.WithTimeout(context.Background(), closeGrace)
		defer cancel()
		if resp, err := h.send(ctx, http.MethodDelete, nil); err == nil {
			_ = resp.Body.Close()
		}
	}
	h.transport.CloseIdleConnections()
}

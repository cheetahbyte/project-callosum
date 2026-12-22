package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
)

// Enrollment is what a client needs to reach one runtime. Registry.Pair
// returns it without a fingerprint; the host adds the fingerprint of its
// certificate before showing it. It contains the secret: show it once and
// carry it to the client over a trusted channel.
type Enrollment struct {
	Name        string `json:"name"`
	Token       string `json:"token"`
	Fingerprint string `json:"fingerprint"` // see Fingerprint
	// Address is the runtime's HOST:PORT, without a scheme. Redeeming an
	// invitation sets it; Registry.Pair does not know it.
	Address string `json:"address,omitempty"`
}

// HTTPClient returns a client that reaches only the enrolled runtime. It
// requires https and a server certificate matching the fingerprint, adds
// the Authorization header itself, and never follows a redirect. When the
// certificate does not match, the handshake fails and nothing of the
// request, the header included, is sent.
//
// An enrollment without a fingerprint is refused: the client never learns
// the certificate from the connection it is about to trust.
func (e Enrollment) HTTPClient() (*http.Client, error) {
	if !strings.HasPrefix(e.Token, tokenPrefix) {
		return nil, errors.New("enrollment has no client token")
	}
	config, err := pinnedTLS(e.Fingerprint)
	if err != nil {
		return nil, fmt.Errorf("enrollment: %w", err)
	}
	return &http.Client{
		Transport: &authTransport{
			token: e.Token,
			// No proxy: the pin describes the runtime, and the environment
			// must not be able to place another party in between. HTTP/1.1
			// only, so that the same transport can upgrade to a WebSocket.
			base: &http.Transport{TLSClientConfig: config, Proxy: nil},
		},
		// A redirect could name another host; the token is for this one.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// authTransport adds the credential to requests on pinned connections.
type authTransport struct {
	token string
	base  *http.Transport
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		// Only a TLS connection is checked against the pin.
		return nil, fmt.Errorf("refusing to send a client credential over %q: https is required", req.URL.Scheme)
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(req)
}

// DialWebSocket opens the runtime's live WebSocket at url ("wss://...")
// through client, which must come from HTTPClient: the upgrade request
// carries the credential in its Authorization header, only over a
// connection whose certificate matches the pin. A refused upgrade returns
// the response with its refusal body unread.
func DialWebSocket(ctx context.Context, client *http.Client, url string) (*websocket.Conn, *http.Response, error) {
	if !strings.HasPrefix(url, "wss://") {
		return nil, nil, fmt.Errorf("refusing to open a WebSocket at %q: wss is required", url)
	}
	return websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client})
}

// CloseIdleConnections closes the idle pinned connections, so that
// http.Client.CloseIdleConnections reaches them.
func (t *authTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

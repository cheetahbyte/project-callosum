package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
)

type Enrollment struct {
	Name        string `json:"name"`
	Token       string `json:"token"`
	Fingerprint string `json:"fingerprint"`
	// Address is the runtime's HOST:PORT, without a scheme. Redeeming an
	// invitation sets it; Registry.Pair does not know it.
	Address string `json:"address,omitempty"`
}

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
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

type authTransport struct {
	token string
	base  *http.Transport
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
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

func (t *authTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

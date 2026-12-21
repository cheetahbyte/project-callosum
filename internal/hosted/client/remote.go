package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// maxMessage bounds one subscription message, like a stream line.
const maxMessage = 16 << 20

// NewRemote returns a paired client for the host serving baseURL
// ("https://host:port"). It reaches only the certificate the enrollment
// pins and sends the credential only to it (see remote.Enrollment). The
// other methods behave as on the socket, with two more refusal codes,
// wire.CodeUnauthenticated and wire.CodeRevoked. A remote client's request
// IDs are its own: another client's commands stay invisible to it.
func NewRemote(baseURL string, enrollment remote.Enrollment) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return nil, fmt.Errorf("remote host URL %q must be https://host:port", baseURL)
	}
	httpClient, err := enrollment.HTTPClient()
	if err != nil {
		return nil, err
	}
	c := New("") // the limits of a socket client
	c.base, c.http = "https://"+u.Host, httpClient
	return c, nil
}

// CloseIdleConnections closes idle connections of the client's transport.
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }

// Subscription is a paired client's live subscription socket (see wire).
// Send and Next may be used concurrently with each other, but each from
// one goroutine at a time.
type Subscription struct {
	conn *websocket.Conn
	// Host is the identity the host sent first. Resubscribe with its
	// InstanceID and the last cursor applied.
	Host wire.HostInfo
}

// ClosedError reports a subscription socket the host closed with a code,
// such as wire.CloseRevoked or wire.CloseOverloaded.
type ClosedError struct {
	Code   int
	Reason string
}

func (e *ClosedError) Error() string {
	return fmt.Sprintf("subscription closed by the host: %s (%d)", e.Reason, e.Code)
}

// IsClosed reports whether err is a *ClosedError with the given code.
func IsClosed(err error, code int) bool {
	var e *ClosedError
	return errors.As(err, &e) && e.Code == code
}

// Subscribe opens the subscription socket of a remote client and reads
// the host's hello. A refused upgrade is an *Error. It never reconnects:
// after a disconnect, subscribe again with the last cursor applied.
func (c *Client) Subscribe(ctx context.Context) (*Subscription, error) {
	if !strings.HasPrefix(c.base, "https://") {
		return nil, errors.New("subscriptions need a remote client")
	}
	conn, resp, err := remote.DialWebSocket(ctx, c.http, "wss://"+strings.TrimPrefix(c.base, "https://")+"/v1/subscribe")
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, decodeError(resp)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrDisconnected, err)
	}
	conn.SetReadLimit(maxMessage)
	s := &Subscription{conn: conn}
	hello, err := s.Next(ctx)
	if err == nil && (hello.Type != wire.MessageHello || hello.Host == nil) {
		err = fmt.Errorf("%w: the first message is %q, not hello", ErrProtocol, hello.Type)
	}
	if err != nil {
		_ = conn.CloseNow()
		return nil, err
	}
	s.Host = *hello.Host
	return s, nil
}

// Send sends one client message.
func (s *Subscription) Send(ctx context.Context, msg wire.ClientMessage) error {
	if err := wsjson.Write(ctx, s.conn, msg); err != nil {
		return s.closed(err)
	}
	return nil
}

// Next returns the next message. When the socket ends it returns a
// *ClosedError if the host gave a reason, or an error wrapping
// ErrDisconnected.
func (s *Subscription) Next(ctx context.Context) (wire.ServerMessage, error) {
	var msg wire.ServerMessage
	if err := wsjson.Read(ctx, s.conn, &msg); err != nil {
		return msg, s.closed(err)
	}
	return msg, nil
}

func (s *Subscription) closed(err error) error {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		return &ClosedError{Code: int(ce.Code), Reason: ce.Reason}
	}
	return fmt.Errorf("%w: %w", ErrDisconnected, err)
}

// Close closes the socket. Closing never cancels a run.
func (s *Subscription) Close() error { return s.conn.Close(websocket.StatusNormalClosure, "") }

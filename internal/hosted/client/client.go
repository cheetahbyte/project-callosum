// Package client talks to a hosted runtime for programs of this module. It is
// package transport, which starts, follows, steers and cancels runs, plus the
// calls whose results are runtime types. Programs outside this module use the
// public client package.
package client

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// Client is a client for one host, on its socket or, for a paired remote
// client, over the network. It is safe for concurrent use.
type Client struct{ *transport.Client }

type (
	// Error is a request the host refused.
	Error = transport.Error
	// Position selects where an events stream begins.
	Position = transport.Position
	// View is the client's picture of a run, folded from frames.
	View = transport.View
)

// The errors of the transport.
var (
	ErrUnavailable  = transport.ErrUnavailable
	ErrDisconnected = transport.ErrDisconnected
	ErrProtocol     = transport.ErrProtocol
)

// New returns a client for the host serving socketPath. It does not
// connect until a request is made.
func New(socketPath string) *Client { return &Client{transport.New(socketPath)} }

// IsCode reports whether err is an *Error with the given code.
func IsCode(err error, code wire.ErrorCode) bool { return transport.IsCode(err, code) }

// Latest begins with a fresh snapshot of the run.
func Latest() Position { return transport.Latest() }

// After resumes after the frame with the given cursor.
func After(cursor uint64) Position { return transport.After(cursor) }

// SocketPath is the default socket of the host of a canonical workspace.
func SocketPath(dataDir, workspace string) (string, error) {
	return transport.SocketPath(dataDir, workspace)
}

// LocalHosts reads answering private checkout sockets without starting a runtime.
func LocalHosts(ctx context.Context, dataDir string) []wire.HostInfo {
	return transport.LocalHosts(ctx, dataDir)
}

// AgentTurn asks the local host to continue a conversation as its current
// project agent. Resend the same request to resolve uncertain acceptance.
func (c *Client) AgentTurn(ctx context.Context, req wire.AgentTurnRequest) (wire.StartResponse, error) {
	return c.Submit(ctx, "/v1/project-agent-turns", req)
}

// Models discovers the host's catalog without starting a run.
func (c *Client) Models(ctx context.Context) (runtime.ModelCatalog, error) {
	var catalog runtime.ModelCatalog
	err := c.Call(ctx, http.MethodGet, "/v1/models", nil, &catalog)
	return catalog, err
}

// Usage reads reported provider usage from the local socket host. Lookup
// failures are carried in the result; a refusal or transport failure is an error.
func (c *Client) Usage(ctx context.Context) (runtime.ProviderUsage, error) {
	if c.Base != transport.SocketBase {
		return runtime.ProviderUsage{}, errors.New("provider usage needs a local host socket")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, transport.SocketBase+"/v1/usage", nil)
	if err != nil {
		return runtime.ProviderUsage{}, errors.New("cannot build the host usage request")
	}
	// Do not follow a redirect or relay untrusted socket response diagnostics.
	resp, err := c.HTTP.Transport.RoundTrip(req)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return runtime.ProviderUsage{}, ctx.Err()
		case errors.Is(err, ErrUnavailable):
			return runtime.ProviderUsage{}, ErrUnavailable
		default:
			return runtime.ProviderUsage{}, errors.New("the connection to the host failed")
		}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return runtime.ProviderUsage{}, &Error{Status: resp.StatusCode, Message: "the host refused the provider usage request"}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, transport.MaxBody+1))
	if ctx.Err() != nil {
		return runtime.ProviderUsage{}, ctx.Err()
	}
	var usage runtime.ProviderUsage
	if err != nil || len(data) > transport.MaxBody || jsonv2.Unmarshal(data, &usage) != nil || usage.Version != 1 || usage.Windows == nil || (usage.Error != "" && len(usage.Windows) != 0) {
		return runtime.ProviderUsage{}, &Error{Status: resp.StatusCode, Message: "the host returned unreadable provider usage"}
	}
	return usage, nil
}

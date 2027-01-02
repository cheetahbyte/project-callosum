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

type Client struct{ *transport.Client }

type (
	Error    = transport.Error
	Position = transport.Position
	View     = transport.View
)

var (
	ErrUnavailable  = transport.ErrUnavailable
	ErrDisconnected = transport.ErrDisconnected
	ErrProtocol     = transport.ErrProtocol
)

func New(socketPath string) *Client { return &Client{transport.New(socketPath)} }

func IsCode(err error, code wire.ErrorCode) bool { return transport.IsCode(err, code) }

func Latest() Position { return transport.Latest() }

func After(cursor uint64) Position { return transport.After(cursor) }

func SocketPath(dataDir, workspace string) (string, error) {
	return transport.SocketPath(dataDir, workspace)
}

func LocalHosts(ctx context.Context, dataDir string) []wire.HostInfo {
	return transport.LocalHosts(ctx, dataDir)
}

func (c *Client) AgentTurn(ctx context.Context, req wire.AgentTurnRequest) (wire.StartResponse, error) {
	return c.Submit(ctx, "/v1/project-agent-turns", req)
}

func (c *Client) Restart(ctx context.Context) error {
	var resp struct {
		Restarting bool `json:"restarting"`
	}
	return c.Call(ctx, http.MethodPost, "/v1/restart", nil, &resp)
}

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

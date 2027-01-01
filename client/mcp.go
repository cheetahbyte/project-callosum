package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

type (
	MCPServerState string
	MCPProbeStatus string

	ConfiguredMCP struct {
		Servers  []ConfiguredMCPServer `json:"servers"`
		Problems []string              `json:"problems"`
	}
	ConfiguredMCPServer struct {
		Name      string         `json:"name"`
		Transport string         `json:"transport,omitempty"`
		State     MCPServerState `json:"state"`
		Reason    string         `json:"reason,omitempty"`
	}
	MCPProbe struct {
		Name       string         `json:"name"`
		Status     MCPProbeStatus `json:"status"`
		Reason     string         `json:"reason,omitempty"`
		Tools      []string       `json:"tools"`
		Incomplete bool           `json:"incomplete,omitempty"`
		CheckedAt  time.Time      `json:"checked_at"`
	}
)

const (
	MCPConfigured MCPServerState = "configured"
	MCPUnusable   MCPServerState = "unusable"

	MCPProbeOK             MCPProbeStatus = "ok"
	MCPProbeUnusable       MCPProbeStatus = "unusable"
	MCPProbeLoginRequired  MCPProbeStatus = "login_required"
	MCPProbeHeaderRejected MCPProbeStatus = "header_rejected"
	MCPProbeTimedOut       MCPProbeStatus = "timed_out"
	MCPProbeFailed         MCPProbeStatus = "failed"
)

func (c *Client) ConfiguredMCP(ctx context.Context, axonHome string) (ConfiguredMCP, error) {
	var view struct {
		Version int `json:"version"`
		ConfiguredMCP
	}
	err := c.mcpCall(ctx, "servers", map[string]string{"axon_home": axonHome}, &view)
	return view.ConfiguredMCP, versioned(err, &view.Version)
}

func (c *Client) ProbeMCP(ctx context.Context, name, axonHome string) (MCPProbe, error) {
	if name == "" {
		return MCPProbe{}, errors.New("empty MCP server name")
	}
	var view struct {
		Version int `json:"version"`
		MCPProbe
	}
	err := c.mcpCall(ctx, "probe", map[string]string{"name": name, "axon_home": axonHome}, &view)
	return view.MCPProbe, versioned(err, &view.Version)
}

func (c *Client) mcpCall(ctx context.Context, path string, input map[string]string, out any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	return c.t.Call(ctx, http.MethodPost, "/v1/mcp/"+path, body, out)
}

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
)

var ErrNoMCPDefinitions = errors.New("the host needs a newer version for this MCP server")

func (c *Client) ManageAssistants(ctx context.Context, req wire.ManageRequest) (json.RawMessage, error) {
	if req.Action == wire.ManageAddIntegration && mcp.NeedsCurrentHost(req.Definition) {
		info, err := c.Host(ctx)
		if err != nil {
			return nil, err
		}
		if !info.MCPDefinitions {
			return nil, ErrNoMCPDefinitions
		}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode management request: %w", err)
	}
	var view json.RawMessage
	err = c.Call(ctx, http.MethodPost, "/v1/assistants/manage", body, &view)
	return view, err
}

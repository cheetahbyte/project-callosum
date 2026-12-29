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

// ErrNoMCPDefinitions reports a host that takes neither a URL nor a command
// that is not an absolute path.
var ErrNoMCPDefinitions = errors.New("the host needs a newer version for this MCP server")

// ManageAssistants performs one management action on the host and returns
// the JSON view it names (see wire.ManageAction). It never retries: after an
// uncertain failure a change may have been made.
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
	err = c.call(ctx, http.MethodPost, "/v1/assistants/manage", body, &view)
	return view, err
}

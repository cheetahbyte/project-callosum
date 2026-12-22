package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// ManageAssistants performs one management action on the host and returns
// the JSON view it names (see wire.ManageAction). It never retries: after an
// uncertain failure a change may have been made.
func (c *Client) ManageAssistants(ctx context.Context, req wire.ManageRequest) (json.RawMessage, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode management request: %w", err)
	}
	var view json.RawMessage
	err = c.call(ctx, http.MethodPost, "/v1/assistants/manage", body, &view)
	return view, err
}

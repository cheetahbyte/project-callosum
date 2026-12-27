package client

import (
	"context"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// SessionMachines lists where the paired host's chats can execute. A host that
// predates the route refuses it, as does the local socket: read the runtime there.
func (c *Client) SessionMachines(ctx context.Context) ([]runtime.SessionMachine, error) {
	var machines []runtime.SessionMachine
	err := c.call(ctx, http.MethodGet, "/v1/session-machines", nil, &machines)
	return machines, err
}

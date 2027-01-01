package rpc

import (
	"context"
	"encoding/json"
)

type chdirParams struct {
	Path string `json:"path,omitempty"`
}

// Chdir changes a local hosted session's working directory. An empty path
// returns to the session directory. Clients receive the new cwd via state_changed.
func (c *Client) Chdir(ctx context.Context, path string) error {
	_, _, err := c.call(ctx, "chdir", chdirParams{Path: path})
	return err
}

func (d *driver) chdir(raw json.RawMessage) (any, *protocolError) {
	if !d.multi {
		return nil, problem("unknown_method", `Unknown method "chdir".`)
	}
	var p chdirParams
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	s := d.sess
	if !s.Config.Settings.ChangeDirectory {
		return nil, problem("disabled", "Changing directories requires changeDirectory to be enabled on the host.")
	}
	if d.active != nil {
		return nil, problem("busy", "Wait for the current run to finish before changing directories.")
	}
	if p.Path == "" {
		p.Path = s.Log.Cwd()
	}
	dir, err := s.Change(p.Path, true)
	if err != nil {
		return nil, problem("operation_failed", err.Error())
	}
	d.broadcastStateChanged()
	if d.onState != nil {
		d.onState()
	}
	return struct {
		Cwd string `json:"cwd"`
	}{dir}, nil
}

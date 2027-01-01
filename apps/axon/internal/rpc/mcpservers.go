package rpc

import (
	"encoding/json"

	"github.com/cheetahbyte/axon/internal/mcp"
)

// sessionMCP returns the MCP servers of a host session, empty until
// set_mcp_servers; the session closes them. Nothing is read from disk.
func (d *driver) sessionMCP() *mcp.Tool {
	if d.mcp == nil {
		d.mcp, _ = mcp.NewSession(nil, nil, d.mcpUnauthorized) // no descriptors: no error
	}
	return d.mcp
}

type mcpUnauthorized struct {
	Type   string `json:"type"`
	Server string `json:"server"`
}

// mcpUnauthorized tells the client that a server rejected its token. It runs
// on the tool goroutine that saw the 401 and only writes one frame.
func (d *driver) mcpUnauthorized(server string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.publish(mcpUnauthorized{"mcp_unauthorized", server})
}

type mcpServerParams struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// setMCPServers replaces the session's MCP servers. A server whose name, URL
// and token all stay keeps its connection; any other is closed for good.
func (d *driver) setMCPServers(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		Servers []mcpServerParams `json:"servers"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if d.host == nil || d.mcp == nil {
		return nil, invalidParams("MCP servers require a host session.")
	}
	ds := make([]mcp.Descriptor, len(p.Servers))
	for i, s := range p.Servers {
		ds[i] = mcp.Descriptor{Name: s.Name, URL: s.URL, Token: s.Token}
	}
	if err := d.mcp.SetServers(ds); err != nil {
		return nil, invalidParams(err.Error()) // names no token
	}
	return struct{}{}, nil
}

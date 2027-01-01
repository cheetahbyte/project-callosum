package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/soma/pkg/auth"

	"github.com/cheetahbyte/axon/internal/mcp"
)

type mcpRequest struct {
	Name   string    `json:"name,omitempty"`
	Action MCPAction `json:"action,omitempty"`
}

// MCPStatus returns the current status of the runtime's MCP servers.
func (c *Client) MCPStatus(ctx context.Context) (MCPStatus, error) {
	return c.mcpRequest(ctx, mcpRequest{})
}

// ActOnMCP applies an action to the named MCP server and returns the resulting status.
func (c *Client) ActOnMCP(ctx context.Context, name string, action MCPAction) (MCPStatus, error) {
	return c.mcpRequest(ctx, mcpRequest{Name: name, Action: action})
}

func (c *Client) mcpRequest(ctx context.Context, p mcpRequest) (MCPStatus, error) {
	var s MCPStatus
	_, raw, err := c.call(ctx, "mcp", p)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(raw, &s)
	return s, err
}

func hostedMCPStatus(states []mcp.ServerState) MCPStatus {
	out := MCPStatus{Servers: make([]MCPServer, 0, len(states))}
	for _, st := range states {
		s := MCPServer{Name: st.Name, Status: hostedMCPServerStatus(st)}
		if st.Transport == "stdio" {
			s.Target = filepath.Base(st.Target)
		} else if u, err := url.Parse(st.Target); err == nil {
			s.Target = u.Host
		}
		if st.Enabled {
			out.Enabled++
			s.Actions = []MCPAction{MCPReconnect, MCPDisable}
			if st.Transport == "http" && st.Auth != mcp.AuthHeader && st.Auth != mcp.AuthClient {
				s.Actions = []MCPAction{MCPReconnect, MCPLogin, MCPDisable}
			}
		} else if st.Off {
			s.Actions = []MCPAction{MCPEnable}
		}
		if st.Connected {
			out.Connected++
			if st.Listed {
				n := len(st.Tools)
				s.ToolCount = &n
			}
		}
		out.Servers = append(out.Servers, s)
	}
	return out
}

func hostedMCPServerStatus(st mcp.ServerState) MCPConnectionStatus {
	switch {
	case st.Off:
		return MCPOff
	case !st.Enabled:
		return MCPConfiguredDisabled
	case st.NeedsAuth && st.Auth == mcp.AuthClient:
		return MCPTokenRejected
	case st.NeedsAuth && st.Auth == mcp.AuthHeader:
		return MCPHeaderRejected
	case st.NeedsAuth:
		return MCPLoginRequired
	case errors.Is(st.Err, context.DeadlineExceeded):
		return MCPTimedOut
	case st.Err != nil:
		return MCPFailed
	case st.Connected:
		return MCPConnected
	default:
		return MCPDisconnected
	}
}

// mcpControl reads or acts on the actual session's MCP tool. Network and
// process I/O run off the dispatcher, with a reply to the requesting client.
func (d *driver) mcpControl(r request) *protocolError { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var p mcpRequest
	if err := params(r.Params, &p); err != nil {
		return err
	}
	tool := d.sess.MCP()
	status := hostedMCPStatus(tool.Snapshot())
	if p.Name == "" && p.Action == "" {
		d.reply(r.ID, status, nil)
		return nil
	}
	if p.Name == "" {
		return invalidParams("An MCP server name is required.")
	}
	switch p.Action {
	case MCPReconnect, MCPDisable, MCPEnable, MCPLogin:
	default:
		return invalidParams("MCP action must be reconnect, login, disable, or enable.")
	}
	var found bool
	for _, st := range status.Servers {
		if st.Name != p.Name {
			continue
		}
		found = true
		if !slices.Contains(st.Actions, p.Action) {
			return invalidParams("That action is not available for this MCP server.")
		}
		break
	}
	if !found {
		return problem("not_found", "No MCP server with that name is configured.")
	}
	client, cwd, root := d.current, d.sess.Dir(), d.sess.Config.Root
	go func() {
		limit := 10 * time.Second
		if p.Action == MCPLogin {
			limit = 5 * time.Minute // the user finishes the login in the browser
		}
		ctx, cancel := context.WithTimeout(d.ctx, limit)
		defer cancel()
		var ok bool
		var failed *protocolError
		switch p.Action {
		case MCPLogin:
			if err := mcpLogin(ctx, root, p.Name); err != nil {
				failed = problem("mcp_login_failed", "MCP login failed: "+loginReason(err))
			} else {
				ok = tool.Reconnect(ctx, cwd, p.Name)
			}
		case MCPReconnect:
			ok = tool.Reconnect(ctx, cwd, p.Name)
		case MCPDisable:
			ok = tool.SetOff(p.Name, true)
		case MCPEnable:
			ok = tool.SetOff(p.Name, false) && tool.Connect(ctx, cwd, p.Name)
		}
		var frame any
		switch {
		case failed != nil:
			frame = replyError(r.ID, failed)
		case ok:
			frame = replyResult(r.ID, hostedMCPStatus(tool.Snapshot()))
		default:
			frame = replyError(r.ID, problem("not_found", "No MCP server with that name is configured."))
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.sendToLocked(client, frame)
	}()
	return nil
}

// mcpLogin runs the OAuth login of the configured server called name.
func mcpLogin(ctx context.Context, root, name string) error {
	servers, _ := mcp.LoadConfig(root)
	for _, c := range servers {
		if c.Name == name {
			return mcp.Login(ctx, root, c, mcp.LoginOptions{OpenBrowser: auth.OpenBrowser, Out: io.Discard})
		}
	}
	return errors.New("no MCP server with that name is configured")
}

// loginReason is the first line of err without the URL of a failed request,
// which can carry a token in its query.
func loginReason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}

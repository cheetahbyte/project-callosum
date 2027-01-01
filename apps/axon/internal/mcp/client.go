package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cheetahbyte/soma/pkg/toolserver"
)

const (
	protocolVersion = toolserver.ProtocolVersion
	clientName      = toolserver.ClientName
)

var supportedVersions = toolserver.SupportedVersions

type rpcMsg = toolserver.RPCMsg

// RPCError is a JSON-RPC error returned by an MCP server.
type RPCError = toolserver.RPCError

// AuthError is an HTTP 401 from a server.
type AuthError struct {
	WWWAuthenticate string
}

func (e *AuthError) Error() string { return "the server answered 401 Unauthorized" }

var errSessionExpired = errors.New("the server ended the session")

// conn moves JSON-RPC messages for one transport.
type conn interface {
	request(ctx context.Context, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string, params any) error
	setVersion(v string)
	dead() bool
	close()
}

// ToolInfo describes an MCP tool and its input and output schemas.
type ToolInfo struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`

	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	ReadOnly     bool            `json:"readOnly,omitempty"` // annotations.readOnlyHint
}

// Content is a content item returned by an MCP tool.
type Content = toolserver.Content

// CallResult is the result of an MCP tool call.
type CallResult = toolserver.CallResult

// Client sends MCP requests over an initialized connection.
type Client struct {
	c            conn
	roots        bool
	Instructions string // the server's usage text from initialize, if any
}

// Connect runs the initialize handshake over c.
func connect(ctx context.Context, c conn, roots bool) (*Client, error) {
	cl := &Client{c: c, roots: roots}
	if err := cl.initialize(ctx); err != nil {
		c.close()
		return nil, err
	}
	return cl, nil
}

func (cl *Client) initialize(ctx context.Context) error {
	capabilities := map[string]any{}
	if cl.roots {
		capabilities["roots"] = map[string]any{}
	}
	raw, err := cl.c.request(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    capabilities,
		"clientInfo":      map[string]any{"name": clientName, "version": "1"},
	})
	if err != nil {
		return err
	}
	var res struct {
		ProtocolVersion string `json:"protocolVersion"`
		Instructions    string `json:"instructions"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("invalid initialize result: %w", err)
	}
	if !supportedVersions[res.ProtocolVersion] {
		return fmt.Errorf("the server speaks MCP version %q, which this client does not support", res.ProtocolVersion)
	}
	cl.c.setVersion(res.ProtocolVersion)
	cl.Instructions = res.Instructions
	return cl.c.notify(ctx, "notifications/initialized", nil)
}

// request retries once after a new handshake when an HTTP session expired.
func (cl *Client) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := cl.c.request(ctx, method, params)
	if errors.Is(err, errSessionExpired) {
		if err := cl.initialize(ctx); err != nil {
			return nil, err
		}
		return cl.c.request(ctx, method, params)
	}
	return raw, err
}

// ListTools retrieves the server's tools, following pagination cursors.
func (cl *Client) ListTools(ctx context.Context) ([]ToolInfo, error) {
	var all []ToolInfo
	cursor := ""
	for range 100 {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := cl.request(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var page struct {
			Tools []struct {
				ToolInfo
				Annotations struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("invalid tools/list result: %w", err)
		}
		for _, t := range page.Tools {
			t.ReadOnly = t.Annotations.ReadOnlyHint
			all = append(all, t.ToolInfo)
		}
		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
	return nil, errors.New("tools/list did not end after 100 pages")
}

// CallTool invokes a named tool with JSON arguments and returns its result.
func (cl *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	raw, err := cl.request(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return CallResult{}, err
	}
	var res CallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return CallResult{}, fmt.Errorf("invalid tools/call result: %w", err)
	}
	return res, nil
}

// Close closes the connection to the MCP server.
func (cl *Client) Close() { cl.c.close() }

// Dead reports whether the connection is no longer usable.
func (cl *Client) Dead() bool { return cl.c.dead() }

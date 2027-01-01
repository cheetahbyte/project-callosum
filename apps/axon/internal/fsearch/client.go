// Package fsearch connects axon to fsearch, an indexed search tool, through
// the MCP server it ships ("fsearch mcp"): one child process per Client.
package fsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/mcp"
)

const (
	handshakeTimeout = 3 * time.Second
	callTimeout      = 2 * time.Minute
)

// Lookup finds the fsearch binary on PATH.
func Lookup() (string, bool) {
	p, err := exec.LookPath("fsearch")
	return p, err == nil
}

// Client is one fsearch child, started when the client is opened, blocked
// on its pipe while idle, and restarted once when a call finds it dead.
// It is safe for concurrent use; the child answers one request at a time.
type Client struct {
	command string
	cwd     string

	mu         sync.Mutex
	cl         *mcp.Client
	closed     bool
	warmCancel context.CancelFunc
	tools      []mcp.ToolInfo
	guide      string
}

var errClosed = errors.New("the fsearch client is closed")

// Open starts "command mcp" in cwd, which becomes the project searches are
// scoped to, and reads the tools and usage text the server offers. It gives
// up after a short bound.
func Open(ctx context.Context, command, cwd string) (*Client, error) {
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	c := &Client{command: command, cwd: cwd}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	cl, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	tools, err := cl.ListTools(ctx)
	if err != nil {
		cl.Close()
		return nil, err
	}
	if err := complete(tools); err != nil {
		cl.Close()
		return nil, err
	}
	c.cl, c.tools, c.guide = cl, tools, cl.Instructions
	return c, nil
}

// complete reports an error unless tools has what replaces grep and find.
func complete(tools []mcp.ToolInfo) error {
	have := map[string]bool{}
	for _, t := range tools {
		have[t.Name] = true
	}
	for _, name := range []string{"grep", "find_files"} {
		if !have[name] {
			return fmt.Errorf("the server has no %s tool", name)
		}
	}
	return nil
}

func (c *Client) dial(ctx context.Context) (*mcp.Client, error) {
	return mcp.DialStdio(ctx, mcp.ServerConfig{Name: "fsearch", Command: c.command, Args: []string{"mcp"}, Roots: []string{c.cwd}}, c.cwd)
}

// Close stops the child and its process group.
func (c *Client) Close() {
	if c.warmCancel != nil {
		c.warmCancel()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.cl != nil {
		c.cl.Close()
		c.cl = nil
	}
}

func (c *Client) connected(ctx context.Context) (*mcp.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A late lookup of a replaced session must not restart its child.
	if c.closed {
		return nil, errClosed
	}
	if c.cl != nil && !c.cl.Dead() {
		return c.cl, nil
	}
	if c.cl != nil {
		c.cl.Close()
		c.cl = nil
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	cl, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	c.cl = cl
	return cl, nil
}

// Call runs an fsearch MCP tool. A dead child is restarted once; an error
// from a child that is alive is returned as it is.
func (c *Client) Call(ctx context.Context, name string, args json.RawMessage) (mcp.CallResult, error) {
	var err error
	for range 2 {
		var cl *mcp.Client
		cl, err = c.connected(ctx)
		if errors.Is(err, errClosed) {
			break
		}
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		var res mcp.CallResult
		res, err = cl.CallTool(cctx, name, args)
		cancel()
		if err == nil {
			return res, nil
		}
		if ctx.Err() != nil || !cl.Dead() {
			break
		}
	}
	return mcp.CallResult{}, err
}

func failure(err error) string {
	var rpc *mcp.RPCError
	switch {
	case errors.As(err, &rpc):
		return "fsearch rejected the call: " + rpc.Message
	case errors.Is(err, context.DeadlineExceeded):
		return "fsearch did not answer in time. Narrow the query or search a smaller folder, or use bash with rg or fd."
	case errors.Is(err, context.Canceled):
		return "Operation aborted"
	case errors.Is(err, errClosed):
		return "fsearch is not available: " + err.Error()
	}
	return "fsearch is not available: " + err.Error() + ". It was restarted once. Use bash with rg or fd for this search."
}

func text(res mcp.CallResult) string {
	var parts []string
	for _, c := range res.Content {
		if c.Type == "text" {
			parts = append(parts, c.Text)
		}
	}
	if len(parts) == 0 && len(res.StructuredContent) > 0 {
		return string(res.StructuredContent)
	}
	return strings.Join(parts, "\n")
}

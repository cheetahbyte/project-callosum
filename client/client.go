package client

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
)

var ErrWrongHost = errors.New("the host does not serve the expected workspace")

type Options struct {
	Workspace string
	DataDir   string
	Socket    string
}

type Client struct {
	t    *transport.Client
	host HostInfo
}

func DefaultDataDir() (string, error) {
	if dir := os.Getenv("CALLOSUM_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the Callosum data directory: %w", err)
	}
	return filepath.Join(home, ".callosum"), nil
}

func Discover(ctx context.Context, dataDir string) ([]HostInfo, error) {
	dataDir, err := resolveDataDir(dataDir)
	if err != nil {
		return nil, err
	}
	hosts := transport.LocalHosts(ctx, dataDir)
	return hosts, ctx.Err()
}

func Open(ctx context.Context, opts Options) (*Client, error) {
	var workspace string
	if opts.Workspace != "" {
		var err error
		if workspace, err = resolveWorkspace(opts.Workspace); err != nil {
			return nil, err
		}
	}
	socket := opts.Socket
	if socket == "" {
		if workspace == "" {
			return nil, errors.New("a workspace or a socket is required")
		}
		dataDir, err := resolveDataDir(opts.DataDir)
		if err != nil {
			return nil, err
		}
		if socket, err = transport.SocketPath(dataDir, workspace); err != nil {
			return nil, err
		}
	}
	c := &Client{t: transport.New(socket)}
	host, err := c.t.Host(ctx)
	if err == nil && (!host.Durable || workspace != "" && host.Workspace != workspace) {
		err = ErrWrongHost
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.host = host
	return c, nil
}

func OpenConversation(ctx context.Context, dataDir, id string) (*Client, error) {
	dataDir, err := resolveDataDir(dataDir)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errors.New("empty conversation ID")
	}
	var failures []error
	for _, host := range transport.LocalHosts(ctx, dataDir) {
		c, openErr := Open(ctx, Options{Workspace: host.Workspace, DataDir: dataDir})
		if openErr == nil {
			if _, openErr = c.t.Conversation(ctx, id); openErr == nil {
				return c, nil
			}
			c.Close()
		}
		if !IsCode(openErr, CodeUnknownConversation) {
			failures = append(failures, openErr)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(failures) > 0 {
		return nil, errors.Join(failures...)
	}
	return nil, fmt.Errorf("%w: no answering host continues conversation %s", ErrUnavailable, id)
}

func resolveWorkspace(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return "", fmt.Errorf("resolve the workspace: %w", err)
	}
	return abs, nil
}

func resolveDataDir(dir string) (string, error) {
	if dir == "" {
		var err error
		if dir, err = DefaultDataDir(); err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("the Callosum data directory %q must be absolute", dir)
	}
	return dir, nil
}

func (c *Client) Close() { c.t.CloseIdleConnections() }

func (c *Client) Host() HostInfo { return c.host }

func (c *Client) Ping(ctx context.Context) (HostInfo, error) { return c.t.Host(ctx) }

func NewRequestID() string { return rand.Text() }

func (c *Client) Start(ctx context.Context, req StartRequest) (StartResponse, error) {
	if req.Workspace == "" {
		req.Workspace = c.host.Workspace
	}
	return c.t.Start(ctx, req)
}

func (c *Client) Follow(ctx context.Context, runID string, from Position, fn func(Frame) error) (View, error) {
	return c.t.Follow(ctx, runID, from, fn)
}

func (c *Client) Run(ctx context.Context, runID string) (Snapshot, error) {
	return c.t.Snapshot(ctx, runID)
}

func (c *Client) ActiveRuns(ctx context.Context) ([]Snapshot, error) { return c.t.List(ctx) }

func (c *Client) Steer(ctx context.Context, runID string, req SteerRequest) (SteerResponse, error) {
	return c.t.Steer(ctx, runID, req)
}

func (c *Client) Cancel(ctx context.Context, runID string) (Snapshot, error) {
	return c.t.Cancel(ctx, runID)
}

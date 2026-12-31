// Package client lets Go programs outside this module direct a local
// Callosum host: start agent runs, stream their text and tool progress, steer
// and cancel them, and read and continue saved conversations.
//
// The host owns every run. Ending a stream, or closing the program, detaches
// and never cancels; only Cancel does. The package runs no model itself: when
// no host answers, calls fail with ErrUnavailable and nothing was sent. Start
// one with "callosum host serve" in the workspace, or use OpenOrStart.
//
//	c, err := client.Open(ctx, client.Options{Workspace: dir})
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//	started, err := c.Start(ctx, client.StartRequest{RequestID: client.NewRequestID(), Prompt: prompt})
//	if err != nil {
//		return err // see Start about resending
//	}
//	var state client.RunState // everything known about the run
//	err = c.Track(ctx, started.Run.RunID, &state, func(f client.Frame) error {
//		return render(&state)
//	})
//	// Later, in this or another connection: c.Track(ctx, state.RunID, &state, ...)
//
// Follow is the lower level: frames only, without recovering missed tools.
//
// Calls impose no deadline of their own, except OpenOrStart. Pass a context
// with one to every call but Track, Follow and AwaitQuestion, whose context
// bounds the whole wait.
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

// ErrWrongHost reports that the host on the socket is not a durable host of
// the expected workspace. Nothing was sent to it.
var ErrWrongHost = errors.New("the host does not serve the expected workspace")

// Options selects a host. Set Workspace, Socket or both.
type Options struct {
	// Workspace is the directory whose host to use. With Socket it is the
	// workspace that host must serve.
	Workspace string
	// DataDir is the host's data directory; default DefaultDataDir. It is
	// not used with Socket.
	DataDir string
	// Socket is the path of a host serving on its own --socket path.
	Socket string
}

// Client talks to one host. It is safe for concurrent use.
type Client struct {
	t    *transport.Client
	host HostInfo
}

// DefaultDataDir is CALLOSUM_HOME, or .callosum in the user's home.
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

// Discover returns the answering hosts of dataDir, or of DefaultDataDir when
// dataDir is empty. It starts none. Hosts on their own socket path are not
// found.
func Discover(ctx context.Context, dataDir string) ([]HostInfo, error) {
	dataDir, err := resolveDataDir(dataDir)
	if err != nil {
		return nil, err
	}
	hosts := transport.LocalHosts(ctx, dataDir)
	return hosts, ctx.Err()
}

// Open connects to a running host and checks its identity. It never starts
// one; see OpenOrStart.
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

// OpenConversation connects to the answering host of dataDir that continues
// conversation id. A conversation in a worktree Callosum provisioned belongs
// to the host of the checkout it was started from, not to its own directory.
// Without such a host the error is ErrUnavailable.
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

// resolveWorkspace is the canonical path a host names its workspace by.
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

// Close releases idle connections. Runs continue on the host.
func (c *Client) Close() { c.t.CloseIdleConnections() }

// Host is the host's identity when the client was opened.
func (c *Client) Host() HostInfo { return c.host }

// Ping asks for the host's current identity. A changed InstanceID means the
// host restarted; its earlier runs are then read from the work history.
func (c *Client) Ping(ctx context.Context) (HostInfo, error) { return c.t.Host(ctx) }

// NewRequestID returns a random request ID.
func NewRequestID() string { return rand.Text() }

// Start starts one run, or the next turn of req.ConversationID. It never
// retries. ErrUnavailable and *Error mean this call started nothing. After any
// other error the run may have started: resend the same request with the same
// RequestID, which reports that run (Duplicate) instead of starting another.
// Keep the ID until Start succeeds; reusing it for other input is
// CodeRequestConflict.
func (c *Client) Start(ctx context.Context, req StartRequest) (StartResponse, error) {
	if req.Workspace == "" {
		req.Workspace = c.host.Workspace
	}
	return c.t.Start(ctx, req)
}

// Follow calls fn for each frame of a run, in order, until its end, and
// reconnects by itself after a broken connection. It never starts or resends
// work. Ending ctx, or an error from fn, detaches from the run and is
// returned.
//
// Latest begins with a snapshot. After(cursor) continues after the last frame
// received, with the missed events or, when the host no longer has them, a
// snapshot. A snapshot replaces everything known about the run; View.Apply
// does this. The returned View folds only the frames of this call, so after a
// resume keep applying frames to the earlier View instead.
//
// When reconnecting fails repeatedly, the error is ErrDisconnected or
// ErrUnavailable and the run may still be working: follow it again later.
func (c *Client) Follow(ctx context.Context, runID string, from Position, fn func(Frame) error) (View, error) {
	return c.t.Follow(ctx, runID, from, fn)
}

// Run returns the current state of a run.
func (c *Client) Run(ctx context.Context, runID string) (Snapshot, error) {
	return c.t.Snapshot(ctx, runID)
}

// ActiveRuns lists the host's runs that have not ended, oldest first.
func (c *Client) ActiveRuns(ctx context.Context) ([]Snapshot, error) { return c.t.List(ctx) }

// Steer records a message that a live run applies before its next model
// request. Like Start it never retries, and resending the same request is safe.
func (c *Client) Steer(ctx context.Context, runID string, req SteerRequest) (SteerResponse, error) {
	return c.t.Steer(ctx, runID, req)
}

// Cancel asks the host to stop a run. It returns before the run settled; its
// stream reports the outcome. Cancelling an ended run changes nothing.
func (c *Client) Cancel(ctx context.Context, runID string) (Snapshot, error) {
	return c.t.Cancel(ctx, runID)
}

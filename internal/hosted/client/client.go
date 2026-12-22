// Package client talks to a hosted runtime over its Unix domain socket,
// following the contract in package wire.
//
// Start a run, then follow it to its end. Follow resumes after a
// disconnect from the last frame it delivered; when the host no longer
// retains those events it sends a snapshot instead, and a snapshot replaces
// everything known about the run (View.Apply does this):
//
//	c := client.New(socketPath)
//	started, err := c.Start(ctx, wire.StartRequest{RequestID: id, Prompt: prompt})
//	if err != nil {
//		return err // resending with the same RequestID is safe; see Start
//	}
//	view, err := c.Follow(ctx, started.Run.RunID, client.Latest(), func(f wire.Frame) error {
//		if f.Snapshot != nil {
//			redraw(f.Snapshot.Text) // discard what was shown, adopt the snapshot's text
//		} else if f.Event.Kind == wire.EventText {
//			show(f.Event.Text)
//		}
//		return nil
//	})
//
// For manual control, Observe opens one stream; after it returns
// ErrDisconnected, call it again with After(cursor of the last frame
// received).
//
// Events are never replayed across a host restart. An in-memory host then
// knows no earlier run (wire.CodeUnknownRun); a durable host reports an
// earlier run from its work history as one snapshot (wire.Snapshot.Saved).
// Host tells them apart and identifies the host process.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// baseURL is a placeholder: every connection goes to the socket.
const baseURL = "http://callosum"

const (
	// maxBody bounds a decoded non-stream response; it matches the stream's
	// line bound because a snapshot is also sent as one line.
	maxBody = 16 << 20
	// maxErrorBody bounds what is read of an error response.
	maxErrorBody = 64 << 10
)

// ErrUnavailable reports that no host is serving the socket: it is missing
// or refuses connections.
var ErrUnavailable = errors.New("hosted runtime unavailable")

// Client is a client for one host, on its socket or, for a paired remote
// client, over the network. It is safe for concurrent use.
type Client struct {
	socketPath string
	base       string // base URL of every request
	http       *http.Client

	// Stream and reconnect limits; overridden by tests.
	maxLine     int
	backoffMin  time.Duration
	backoffMax  time.Duration
	maxAttempts int
}

// New returns a client for the host serving socketPath. It does not
// connect until a request is made.
func New(socketPath string) *Client {
	dialer := &net.Dialer{}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, "unix", socketPath)
			if err != nil && (errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)) {
				return nil, fmt.Errorf("%w: no host is serving %s: %w", ErrUnavailable, socketPath, err)
			}
			return conn, err
		},
		DisableCompression: true,
	}
	return &Client{
		socketPath:  socketPath,
		base:        baseURL,
		http:        &http.Client{Transport: transport},
		maxLine:     16 << 20,
		backoffMin:  50 * time.Millisecond,
		backoffMax:  time.Second,
		maxAttempts: 8,
	}
}

// Error is a request the host refused. Message is safe to show. Code is
// empty when the host's error body could not be decoded.
type Error struct {
	Status  int
	Code    wire.ErrorCode
	Message string
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("hosted runtime: %s (HTTP %d)", e.Message, e.Status)
	}
	return fmt.Sprintf("hosted runtime: %s (%s, HTTP %d)", e.Message, e.Code, e.Status)
}

// IsCode reports whether err is an *Error with the given code.
func IsCode(err error, code wire.ErrorCode) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// Start asks the host to start one run. It never retries. After an
// uncertain failure (for example a broken connection or an expired
// deadline) the run may or may not have started; resending the same
// request with the same RequestID is safe, because the host reports the
// existing run instead of starting another, but the decision is the
// caller's. Pass a ctx with a deadline: none is imposed here.
func (c *Client) Start(ctx context.Context, req wire.StartRequest) (wire.StartResponse, error) {
	return c.start(ctx, "/v1/runs", req)
}

// AgentTurn asks the local host to continue a conversation as its current
// project agent. Resend the same request to resolve uncertain acceptance.
func (c *Client) AgentTurn(ctx context.Context, req wire.AgentTurnRequest) (wire.StartResponse, error) {
	return c.start(ctx, "/v1/project-agent-turns", req)
}

func (c *Client) start(ctx context.Context, path string, req any) (wire.StartResponse, error) {
	var resp wire.StartResponse
	body, err := json.Marshal(req)
	if err != nil {
		return resp, fmt.Errorf("encode start request: %w", err)
	}
	err = c.call(ctx, http.MethodPost, path, body, &resp)
	return resp, err
}

// Host returns the identity of the host serving the socket: its instance
// ID, which changes when the host restarts, and for a durable host its
// workspace. Pass a ctx with a deadline: none is imposed here.
func (c *Client) Host(ctx context.Context) (wire.HostInfo, error) {
	var info wire.HostInfo
	err := c.call(ctx, http.MethodGet, "/v1/host", nil, &info)
	return info, err
}

// Models discovers the host's catalog without starting a run.
func (c *Client) Models(ctx context.Context) (runtime.ModelCatalog, error) {
	var catalog runtime.ModelCatalog
	err := c.call(ctx, http.MethodGet, "/v1/models", nil, &catalog)
	return catalog, err
}

// Usage reads reported provider usage from the local socket host. Lookup
// failures are carried in the result; a refusal or transport failure is an error.
func (c *Client) Usage(ctx context.Context) (runtime.ProviderUsage, error) {
	if c.socketPath == "" {
		return runtime.ProviderUsage{}, errors.New("provider usage needs a local host socket")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/usage", nil)
	if err != nil {
		return runtime.ProviderUsage{}, errors.New("cannot build the host usage request")
	}
	// Do not follow a redirect or relay untrusted socket response diagnostics.
	resp, err := c.http.Transport.RoundTrip(req)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return runtime.ProviderUsage{}, ctx.Err()
		case errors.Is(err, ErrUnavailable):
			return runtime.ProviderUsage{}, ErrUnavailable
		default:
			return runtime.ProviderUsage{}, errors.New("the connection to the host failed")
		}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return runtime.ProviderUsage{}, &Error{Status: resp.StatusCode, Message: "the host refused the provider usage request"}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if ctx.Err() != nil {
		return runtime.ProviderUsage{}, ctx.Err()
	}
	var usage runtime.ProviderUsage
	if err != nil || len(data) > maxBody || jsonv2.Unmarshal(data, &usage) != nil || usage.Version != 1 || usage.Windows == nil || (usage.Error != "" && len(usage.Windows) != 0) {
		return runtime.ProviderUsage{}, &Error{Status: resp.StatusCode, Message: "the host returned unreadable provider usage"}
	}
	return usage, nil
}

// Snapshot returns the current state of a run. Pass a ctx with a
// deadline: none is imposed here.
func (c *Client) Snapshot(ctx context.Context, runID string) (wire.Snapshot, error) {
	var snap wire.Snapshot
	path, err := runPath(runID, "")
	if err != nil {
		return snap, err
	}
	err = c.call(ctx, http.MethodGet, path, nil, &snap)
	return snap, err
}

// Conversation returns the latest run snapshot of the exact conversation ID.
// Pass a ctx with a deadline: none is imposed here.
func (c *Client) Conversation(ctx context.Context, conversationID string) (wire.Snapshot, error) {
	var snap wire.Snapshot
	if conversationID == "" {
		return snap, errors.New("empty conversation ID")
	}
	err := c.call(ctx, http.MethodGet, "/v1/conversations/"+url.PathEscape(conversationID), nil, &snap)
	return snap, err
}

// Cancel asks the host to cancel a run and returns its state. It is
// idempotent. Pass a ctx with a deadline: none is imposed here.
func (c *Client) Cancel(ctx context.Context, runID string) (wire.Snapshot, error) {
	var snap wire.Snapshot
	path, err := runPath(runID, "/cancel")
	if err != nil {
		return snap, err
	}
	err = c.call(ctx, http.MethodPost, path, nil, &snap)
	return snap, err
}

// List returns the runs the host holds that have not ended, oldest first.
// Pass a ctx with a deadline: none is imposed here.
func (c *Client) List(ctx context.Context) ([]wire.Snapshot, error) {
	var resp wire.RunsResponse
	err := c.call(ctx, http.MethodGet, "/v1/runs", nil, &resp)
	return resp.Runs, err
}

// Steer records steering for a live run of a durable host. Like Start it
// never retries; resending the same request is safe and reports the
// steering already recorded (Duplicate). Pass a ctx with a deadline: none
// is imposed here.
func (c *Client) Steer(ctx context.Context, runID string, req wire.SteerRequest) (wire.SteerResponse, error) {
	var resp wire.SteerResponse
	path, err := runPath(runID, "/steer")
	if err != nil {
		return resp, err
	}
	body, err := json.Marshal(req)
	if err != nil {
		return resp, fmt.Errorf("encode steer request: %w", err)
	}
	err = c.call(ctx, http.MethodPost, path, body, &resp)
	return resp, err
}

func runPath(runID, suffix string) (string, error) {
	if runID == "" {
		return "", errors.New("empty run ID")
	}
	return "/v1/runs/" + url.PathEscape(runID) + suffix, nil
}

// call sends one non-stream request and decodes a 2xx response into out.
func (c *Client) call(ctx context.Context, method, path string, body []byte, out any) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	return c.exchange(ctx, method, path, reader, wire.ContentJSON, out)
}

// exchange is call for a body of another content type.
func (c *Client) exchange(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	resp, err := c.send(ctx, method, path, body, contentType)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return decodeError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("decode %s %s response: %w", method, path, err)
	}
	return nil
}

// send performs a request. contentType describes body, which may be nil. The
// caller closes the response body.
func (c *Client) send(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var uerr *url.Error
		if errors.As(err, &uerr) && errors.Is(uerr.Err, ErrUnavailable) {
			return nil, uerr.Err
		}
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return resp, nil
}

// decodeError turns a non-2xx response into an *Error without echoing an
// undecodable body.
func decodeError(resp *http.Response) *Error {
	var body wire.ErrorResponse
	err := json.NewDecoder(io.LimitReader(resp.Body, maxErrorBody)).Decode(&body)
	if err != nil || body.Error.Code == "" {
		return &Error{
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("unexpected response %q", resp.Status),
		}
	}
	return &Error{Status: resp.StatusCode, Code: body.Error.Code, Message: body.Error.Message}
}

// Position selects where an events stream begins.
type Position struct {
	after  uint64
	resume bool
}

// Latest begins with a fresh snapshot of the run.
func Latest() Position { return Position{} }

// After resumes after the frame with the given cursor: the host replays
// the following events when it still retains them, or sends a snapshot.
func After(cursor uint64) Position { return Position{after: cursor, resume: true} }

func (p Position) query() string {
	if !p.resume {
		return ""
	}
	return "?after=" + strconv.FormatUint(p.after, 10)
}

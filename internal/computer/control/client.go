package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// ErrUnavailable means the client could not connect to the owner socket.
var ErrUnavailable = errors.New("cannot reach the Computer owner")

// Client talks to a live Computer hub without owning its connections.
type Client struct{ socketPath string }

// NewClient creates a client for a trusted, owner-only Unix socket. It does
// not connect until a request is made.
func NewClient(socketPath string) *Client { return &Client{socketPath: socketPath} }

// Pair issues a single-use token for the Computer operator. A blank addr
// uses the server's default dial address. The caller must protect the token.
func (client *Client) Pair(ctx context.Context, name, addr string, ttl time.Duration) (string, error) {
	reply, err := client.admin(ctx, controlRequest{Op: "pair", Name: name, Addr: addr, TTL: ttl})
	if err != nil {
		return "", err
	}
	if reply.Token == "" {
		return "", errors.New("owner returned no pairing token")
	}
	return reply.Token, nil
}

// Computers lists paired Computers and their current advertised Capabilities.
func (client *Client) Computers(ctx context.Context) ([]computer.ComputerInfo, error) {
	reply, err := client.admin(ctx, controlRequest{Op: "computers"})
	return reply.Computers, err
}

// Revoke forgets a paired Computer and closes its connection.
func (client *Client) Revoke(ctx context.Context, id string) error {
	_, err := client.admin(ctx, controlRequest{Op: "revoke", Computer: id})
	return err
}

func (client *Client) admin(ctx context.Context, req controlRequest) (controlReply, error) {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	reply, _, err := client.call(ctx, req)
	return reply, err
}

// Do sends a run operation once, without waiting for a disconnected Computer
// or relaying progress. The request must name an OperationID and leave Wait
// zero. Loss of confirmation after possible dispatch is interrupted, never
// replayed. The caller's context bounds the wait and cancels the tool call.
func (client *Client) Do(ctx context.Context, req computer.Request, _ func(string)) computer.Outcome {
	reply, sent, err := client.call(ctx, controlRequest{Op: "operation", Operation: &req})
	if got := reply.Outcome; err == nil && got != nil && got.OperationID == req.OperationID &&
		got.Computer == req.Computer && got.Workspace == req.Workspace && got.Capability == req.Capability {
		return *got
	}
	out := computer.Outcome{OperationID: req.OperationID, Computer: req.Computer, Workspace: req.Workspace, Capability: req.Capability}
	if sent {
		out.Status = computer.StatusInterrupted
		out.Error = "the Computer owner did not confirm the operation; its effect is unknown and it was not replayed"
	} else {
		out.Status = computer.StatusDisconnected
		out.Error = "the Computer owner is unavailable; nothing was sent"
	}
	return out
}

// call sends exactly once. sent means the request may have reached the hub.
func (client *Client) call(ctx context.Context, req controlRequest) (reply controlReply, sent bool, err error) {
	d := net.Dialer{Timeout: controlTimeout}
	conn, err := d.DialContext(ctx, "unix", client.socketPath)
	if err != nil {
		return reply, false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer closeIgnoring(conn)
	stop := context.AfterFunc(ctx, func() { closeIgnoring(conn) })
	defer stop()
	if err = conn.SetWriteDeadline(time.Now().Add(controlTimeout)); err != nil {
		return reply, false, err
	}
	if err = json.NewEncoder(conn).Encode(req); err != nil {
		return reply, true, err
	}
	if err = readControl(conn, &reply); err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return reply, true, err
}

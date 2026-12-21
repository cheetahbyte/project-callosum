// Package control connects a runtime to a Computer hub over an owner-only
// Unix socket. It does not own the Computer listener or any runs.
package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// SocketName is the conventional operator socket filename in the Hub state directory.
const SocketName = "control.sock"

const (
	controlTimeout = 10 * time.Second
	controlLimit   = 2 * computer.MaxFrameBytes
)

type controlRequest struct {
	Op        string
	Name      string            `json:",omitempty"`
	Addr      string            `json:",omitempty"`
	TTL       time.Duration     `json:",omitempty"`
	Computer  string            `json:",omitempty"`
	Operation *computer.Request `json:",omitempty"`
}

type controlReply struct {
	Error     string                  `json:",omitempty"`
	Token     string                  `json:",omitempty"`
	Computers []computer.ComputerInfo `json:",omitempty"`
	Outcome   *computer.Outcome       `json:",omitempty"`
}

// Serve handles requests on an already secured Unix listener. addr is the
// default dial address for pairing. The listener closes when ctx ends.
func Serve(ctx context.Context, ln net.Listener, hub *computer.Hub, addr string) error {
	var handlers sync.WaitGroup
	defer handlers.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { closeIgnoring(ln) })
	defer stop()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		handlers.Go(func() { handleControl(ctx, conn, hub, addr) })
	}
}

func handleControl(ctx context.Context, conn net.Conn, hub *computer.Hub, addr string) {
	defer closeIgnoring(conn)
	stop := context.AfterFunc(ctx, func() { closeIgnoring(conn) })
	defer stop()
	if err := conn.SetReadDeadline(time.Now().Add(controlTimeout)); err != nil {
		return
	}
	var req controlRequest
	if err := readControl(conn, &req); err != nil || conn.SetReadDeadline(time.Time{}) != nil {
		return
	}
	reply := dispatchControl(ctx, conn, hub, addr, req)
	if err := conn.SetWriteDeadline(time.Now().Add(controlTimeout)); err == nil {
		_ = json.NewEncoder(conn).Encode(reply)
	}
}

func dispatchControl(ctx context.Context, conn net.Conn, hub *computer.Hub, addr string, req controlRequest) controlReply {
	switch req.Op {
	case "pair":
		if req.Addr != "" {
			addr = req.Addr
		}
		if !dialable(addr) {
			return controlReply{Error: "pairing needs a reachable host and nonzero port"}
		}
		token, err := hub.NewPairing(req.Name, addr, req.TTL)
		if err != nil {
			return controlReply{Error: err.Error()}
		}
		return controlReply{Token: token}
	case "computers":
		return controlReply{Computers: hub.Computers()}
	case "revoke":
		if err := hub.Revoke(req.Computer); err != nil {
			return controlReply{Error: err.Error()}
		}
		return controlReply{}
	case "operation":
		if req.Operation == nil || req.Operation.OperationID == "" || req.Operation.Wait != 0 {
			return controlReply{Error: "invalid operation request"}
		}
		// Only the operation belongs to this connection. The foreground runtime
		// owns the run independently and closing the socket cancels its tool call.
		opCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() { var b [1]byte; _, _ = conn.Read(b[:]); cancel() }()
		out := hub.Do(opCtx, *req.Operation, nil)
		return controlReply{Outcome: &out}
	default:
		return controlReply{Error: "unknown control request"}
	}
}

func dialable(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 0 && !net.ParseIP(host).IsUnspecified()
}

func readControl(r io.Reader, dst any) error {
	line, err := bufio.NewReader(&io.LimitedReader{R: r, N: controlLimit}).ReadBytes('\n')
	if err != nil {
		return errors.New("incomplete or oversized control message")
	}
	return json.Unmarshal(line, dst)
}

func closeIgnoring(c io.Closer) { _ = c.Close() }

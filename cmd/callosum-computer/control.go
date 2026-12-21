package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

const (
	socketName     = "control.sock"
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

func runtimeServe(c command, args []string) error {
	fs := flags("runtime serve")
	state := fs.String("state", "", "")
	listen := fs.String("listen", "", "")
	if err := parse(fs, args, 0, "--state and --listen are", state, listen); err != nil {
		return err
	}
	dir, err := privateState(*state, true)
	if err != nil {
		return err
	}
	lock, err := lockState(dir)
	if err != nil {
		return err
	}
	defer closeIgnoring(lock)
	socket, err := listenControl(c.ctx, dir)
	if err != nil {
		return err
	}
	defer closeIgnoring(socket)
	hub, err := computer.OpenHub(dir, slog.New(slog.NewTextHandler(c.diag, nil)))
	if err != nil {
		return err
	}
	tcp, err := (&net.ListenConfig{}).Listen(c.ctx, "tcp", *listen)
	if err != nil {
		return err
	}
	defer closeIgnoring(tcp)
	return serve(c, hub, socket, tcp)
}

func serve(c command, hub *computer.Hub, socket, tcp net.Listener) error {
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- hub.Serve(ctx, tcp) }()
	go func() { done <- serveControl(ctx, socket, hub, tcp.Addr().String()) }()
	_, err := fmt.Fprintf(c.out, "listening %s fingerprint %s\n", tcp.Addr(), hub.Fingerprint())
	if err != nil {
		cancel()
	}
	first := <-done
	cancel()
	return errors.Join(err, first, <-done)
}

func serveControl(ctx context.Context, ln net.Listener, hub *computer.Hub, addr string) error {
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
			return controlReply{Error: "use --addr with a reachable host and nonzero port"}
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

type controlClient string // owner-only state directory containing the socket

func controlFor(state string) (controlClient, error) {
	dir, err := privateState(state, false)
	return controlClient(dir), err
}

// call sends exactly once. sent means the request may have reached the hub.
func (client controlClient) call(ctx context.Context, req controlRequest) (reply controlReply, sent bool, err error) {
	d := net.Dialer{Timeout: controlTimeout}
	conn, err := d.DialContext(ctx, "unix", filepath.Join(string(client), socketName))
	if err != nil {
		return reply, false, fmt.Errorf("cannot reach the Computer owner; start 'runtime serve': %w", err)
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

func admin(c command, state string, req controlRequest) (controlReply, error) {
	client, err := controlFor(state)
	if err != nil {
		return controlReply{}, err
	}
	ctx, cancel := context.WithTimeout(c.ctx, controlTimeout)
	defer cancel()
	reply, _, err := client.call(ctx, req)
	return reply, err
}

func runtimePair(c command, args []string) error {
	fs := flags("runtime pair")
	state := fs.String("state", "", "")
	name := fs.String("name", "", "")
	addr := fs.String("addr", "", "")
	ttl := fs.Duration("ttl", 10*time.Minute, "")
	if err := parse(fs, args, 0, "--state and --name are", state, name); err != nil {
		return err
	}
	if *ttl <= 0 {
		return fmt.Errorf("%w: --ttl must be positive", errUsage)
	}
	reply, err := admin(c, *state, controlRequest{Op: "pair", Name: *name, Addr: *addr, TTL: *ttl})
	if err != nil {
		return err
	}
	if reply.Token == "" {
		return errors.New("owner returned no pairing token")
	}
	_, err = fmt.Fprintln(c.out, reply.Token)
	return err
}

func runtimeComputers(c command, args []string) error {
	fs := flags("runtime computers")
	state := fs.String("state", "", "")
	if err := parse(fs, args, 0, "--state is", state); err != nil {
		return err
	}
	reply, err := admin(c, *state, controlRequest{Op: "computers"})
	if err != nil {
		return err
	}
	if reply.Computers == nil {
		reply.Computers = []computer.ComputerInfo{}
	}
	return json.NewEncoder(c.out).Encode(reply.Computers)
}

func runtimeRevoke(c command, args []string) error {
	fs := flags("runtime revoke")
	state := fs.String("state", "", "")
	id := fs.String("computer", "", "")
	if err := parse(fs, args, 0, "--state and --computer are", state, id); err != nil {
		return err
	}
	_, err := admin(c, *state, controlRequest{Op: "revoke", Computer: *id})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.out, "revoked %s\n", *id)
	return err
}

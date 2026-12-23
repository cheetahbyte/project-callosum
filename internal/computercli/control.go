package computercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

func runtimeServe(c command, args []string) error {
	fs := flags("runtime serve")
	state := fs.String("state", "", "")
	listen := fs.String("listen", "", "")
	if err := parse(fs, args, 0, "--state and --listen are", state, listen); err != nil {
		return err
	}
	dir, err := computer.PrivateState(*state, true)
	if err != nil {
		return err
	}
	lock, err := computer.LockState(dir)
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
	go func() { done <- control.Serve(ctx, socket, hub, tcp.Addr().String()) }()
	_, err := fmt.Fprintf(c.out, "listening %s fingerprint %s\n", tcp.Addr(), hub.Fingerprint())
	if err != nil {
		cancel()
	}
	first := <-done
	cancel()
	return errors.Join(err, first, <-done)
}

func controlFor(state string) (*control.Client, error) {
	dir, err := computer.PrivateState(state, false)
	if err != nil {
		return nil, err
	}
	return control.NewClient(filepath.Join(dir, control.SocketName)), nil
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
	client, err := controlFor(*state)
	if err != nil {
		return err
	}
	token, err := client.Pair(c.ctx, *name, *addr, *ttl)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(c.out, token)
	return err
}

func runtimeComputers(c command, args []string) error {
	fs := flags("runtime computers")
	state := fs.String("state", "", "")
	if err := parse(fs, args, 0, "--state is", state); err != nil {
		return err
	}
	client, err := controlFor(*state)
	if err != nil {
		return err
	}
	computers, err := client.Computers(c.ctx)
	if err != nil {
		return err
	}
	if computers == nil {
		computers = []computer.ComputerInfo{}
	}
	return json.NewEncoder(c.out).Encode(computers)
}

func runtimeRevoke(c command, args []string) error {
	fs := flags("runtime revoke")
	state := fs.String("state", "", "")
	id := fs.String("computer", "", "")
	if err := parse(fs, args, 0, "--state and --computer are", state, id); err != nil {
		return err
	}
	client, err := controlFor(*state)
	if err != nil {
		return err
	}
	if err = client.Revoke(c.ctx, *id); err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.out, "revoked %s\n", *id)
	return err
}

package main

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func TestUnconfirmedControlDispatchIsNotRetried(t *testing.T) {
	dir := shortTempDir(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", filepath.Join(dir, socketName))
	if err != nil {
		t.Fatal(err)
	}
	defer closeIgnoring(ln)
	stop := context.AfterFunc(ctx, func() { closeIgnoring(ln) })
	defer stop()
	req := computer.Request{OperationID: "run-operation-1", Computer: "cmp_fixture", Workspace: "fixture", Capability: computer.CapRead, Args: []byte(`{"path":"notes.txt"}`)}
	server := make(chan error, 1)
	go func() { server <- loseConfirmation(ln, req.OperationID) }()
	hub := remoteHub{client: controlClient(dir)}
	out := hub.Do(ctx, req, nil)
	if ctx.Err() != nil {
		t.Fatal("transport waited instead of settling the lost reply")
	}
	if err := <-server; err != nil {
		t.Fatal(err)
	}
	if out.OperationID != req.OperationID || out.Status != computer.StatusInterrupted || !strings.Contains(out.Error, "unknown") {
		t.Fatalf("a sent operation with no confirmation must remain uncertain: %+v", out)
	}
}

func loseConfirmation(ln net.Listener, id string) error {
	conn, err := ln.Accept()
	if err != nil {
		return err
	}
	defer closeIgnoring(conn)
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	var got controlRequest
	if err := readControl(conn, &got); err != nil {
		return err
	}
	if got.Op != "operation" || got.Operation == nil || got.Operation.OperationID != id {
		return fmt.Errorf("did not receive expected operation %s", id)
	}
	// Drop this reply, leaving ln open. An attempted second dispatch would
	// block until the context ends, which the caller checks separately.
	return nil
}

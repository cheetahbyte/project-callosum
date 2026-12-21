package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func TestUnconfirmedControlDispatchIsNotRetried(t *testing.T) {
	for _, tc := range []struct{ name, replyID string }{
		{name: "dropped confirmation"},
		{name: "confirmation for another operation", replyID: "different-id"},
	} {
		t.Run(tc.name, func(t *testing.T) { assertUnconfirmed(t, tc.replyID) })
	}
}

func assertUnconfirmed(t *testing.T, replyID string) {
	t.Helper()
	dir := shortSocketDir(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", filepath.Join(dir, SocketName))
	if err != nil {
		t.Fatal(err)
	}
	defer closeIgnoring(ln)
	stop := context.AfterFunc(ctx, func() { closeIgnoring(ln) })
	defer stop()
	req := computer.Request{OperationID: "run-operation-1", Computer: "cmp_fixture", Workspace: "fixture", Capability: computer.CapRead, Args: []byte(`{"path":"notes.txt"}`)}
	server := make(chan error, 1)
	go func() { server <- serveConfirmation(ln, req.OperationID, replyID) }()
	client := NewClient(ln.Addr().String())
	out := client.Do(ctx, req, nil)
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

func serveConfirmation(ln net.Listener, id, replyID string) error {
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
	// The listener remains open. Any second dispatch would block until
	// the context ends, which the caller checks separately.
	if replyID == "" {
		return nil
	}
	if err := conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	return json.NewEncoder(conn).Encode(controlReply{Outcome: &computer.Outcome{
		OperationID: replyID, Computer: got.Operation.Computer, Workspace: got.Operation.Workspace,
		Capability: got.Operation.Capability, Status: computer.StatusOK,
	}})
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "callosum-control-") //nolint:usetesting // macOS Unix socket paths are limited to 103 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

func TestUnavailableControlOwnerReportsNothingSent(t *testing.T) {
	client := NewClient(filepath.Join(shortSocketDir(t), SocketName))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req := computer.Request{OperationID: "run-operation-1", Computer: "cmp_fixture", Workspace: "fixture", Capability: computer.CapRead}
	out := client.Do(ctx, req, nil)
	if out.OperationID != req.OperationID || out.Status != computer.StatusDisconnected || !strings.Contains(out.Error, "nothing was sent") {
		t.Fatalf("an unreachable owner must report that nothing was sent: %+v", out)
	}
}

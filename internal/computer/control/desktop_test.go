package control_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

func TestUnpairedDesktopRefusesWithoutDispatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	state, err := os.MkdirTemp("/tmp", "ctl-") //nolint:usetesting // macOS limits Unix socket paths to 103 bytes.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(state) }()
	h, err := computer.OpenHub(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, "unix", filepath.Join(state, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- control.Serve(ctx, l, h, "127.0.0.1:1234") }()
	out := control.NewClient(l.Addr().String()).Do(ctx, computer.Request{Computer: "unknown", Workspace: "desktop", OperationID: "id", Capability: computer.CapDesktop}, nil)
	if out.Status != computer.StatusDenied {
		t.Errorf("unknown computer must fail, got %+v", out)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

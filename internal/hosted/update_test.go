//go:build darwin || linux

package hosted_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func TestUpdateWaitsForJobAndClosesAdmission(t *testing.T) {
	ctx := testCtx(t)
	path := filepath.Join(shortDir(t), "h.sock")
	h := serveHost(t, path, hosted.Options{Runtime: jobRuntime(t.TempDir(), t.TempDir())})
	c := client.New(path)
	defer c.CloseIdleConnections()
	initial, err := c.Host(ctx)
	if err != nil || initial.Version == "" || initial.UpdatePending {
		t.Fatal(initial, err)
	}
	gate := filepath.Join(t.TempDir(), "finish")
	request := wire.StartJobRequest{RequestID: "before", Command: jobCommand("check", gate)}
	started, err := c.StartJob(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if h.host.PrepareUpdate(true) {
		t.Fatal("restart allowed during job")
	}
	busy, err := c.Host(ctx)
	if err != nil || !busy.UpdatePending || busy.InstanceID != initial.InstanceID {
		t.Fatal(busy, err)
	}
	if h.host.PrepareUpdate(false) {
		t.Fatal("restart without replacement")
	}
	if info, readErr := c.Host(ctx); readErr != nil || info.UpdatePending {
		t.Fatal(info, readErr)
	}
	if err = os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	waitJob(ctx, t, c, started.Job.ID, func(j wire.Job) bool { return j.State == "exited" })
	for !h.host.PrepareUpdate(true) {
		if ctx.Err() != nil {
			t.Fatal("still pending after job exited")
		}
		time.Sleep(time.Millisecond)
	}
	request.RequestID = "after"
	if _, startErr := c.StartJob(ctx, request); !client.IsCode(startErr, wire.CodeShuttingDown) {
		t.Fatal("job admitted during restart", startErr)
	}
	if _, startErr := c.Start(ctx, wire.StartRequest{RequestID: "another", Prompt: "hello"}); !client.IsCode(startErr, wire.CodeShuttingDown) {
		t.Fatal("run admitted during restart", startErr)
	}
}

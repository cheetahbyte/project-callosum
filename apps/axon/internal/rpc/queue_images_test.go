package rpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

func TestHostedQueueCanTakeBackImagesBeforeAbort(t *testing.T) {
	sock, _, _ := startTestHub(t, time.Second, func(ctx context.Context, _ core.Sink, _ core.QueuedMessage) error {
		<-ctx.Done()
		return ctx.Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cl, err := DialUnix(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	if _, err := cl.Hello(ctx); err != nil {
		t.Fatal(err)
	}
	op, err := cl.Prompt(ctx, "first", nil)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	imgs := []ImageParam{{Name: "recover.png", Data: base64.StdEncoding.EncodeToString(data.Bytes())}}
	var reqID int64
	if err := cl.QueueInput(ctx, op, "with image", imgs, true, func(id int64, err error) {
		if err != nil {
			t.Fatal(err)
		}
		reqID = id
	}); err != nil {
		t.Fatal(err)
	}
	taken := false
	if err := cl.TakeQueuedInOrder(ctx, op, func(ids []int64, texts []string, err error) {
		if err != nil || len(ids) != 1 || ids[0] != reqID || len(texts) != 1 || texts[0] != "with image" {
			t.Fatalf("take returned IDs %v and texts %q for queued input %d (%v)", ids, texts, reqID, err)
		}
		taken = true
	}); err != nil {
		t.Fatal(err)
	}
	if err := cl.Abort(ctx, op); err != nil {
		t.Fatal(err)
	}
	n := waitNote(t, cl.Notifications(), func(n Notification) bool {
		if n.ApplyReply != nil {
			n.ApplyReply()
		}
		return n.Type == "operation_finished"
	})
	if !taken || len(n.OpFinished.UndeliveredRequestIDs) != 0 {
		t.Fatalf("take did not recover the input before abort: taken=%t, finish=%+v", taken, n.OpFinished)
	}
}

func TestHostedQueueDeliversImageInputs(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, tc := range []struct {
		name     string
		followUp bool
	}{
		{"steer", false},
		{"follow_up", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			g := gateProvider{make(chan struct{}, 1), make(chan struct{})}
			rt := newDriverRuntime(t)
			hub, err := NewHub(ctx, HubOptions{open: func(_ context.Context, o app.Options) (*sessionRuntime, error) {
				rt.Agent = agent.New(agent.Options{Log: rt.Log, Provider: g, Sink: o.Sink})
				rt.run = rt.Agent.RunQueued
				return rt, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			dir, err := os.MkdirTemp("/tmp", "axq-") // Unix socket path length on macOS.
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.RemoveAll(dir) }()
			socket := filepath.Join(dir, "s")
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- hub.Serve(ln) }()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("hub: %v", err)
				}
			}()
			cl, err := DialUnix(ctx, socket)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cl.Close() }()
			if _, err := cl.Hello(ctx); err != nil {
				t.Fatal(err)
			}
			op, err := cl.Prompt(ctx, "first", nil)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-g.started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var pngData bytes.Buffer
			if err := png.Encode(&pngData, image.NewGray(image.Rect(0, 0, 2, 1))); err != nil {
				t.Fatal(err)
			}
			imgs := []ImageParam{{Name: "test.png", Data: base64.StdEncoding.EncodeToString(pngData.Bytes())}}
			var id int64
			var replyErr error
			if err := cl.QueueInput(ctx, op, "", imgs, tc.followUp, func(req int64, err error) { id, replyErr = req, err }); err != nil {
				t.Fatal(err)
			}
			// Let the operation finish before consuming any replies or events.
			close(g.release)
			n := waitNote(t, cl.Notifications(), func(n Notification) bool {
				if n.ApplyReply != nil {
					n.ApplyReply()
				}
				return n.Event != nil && n.Event.Kind == core.EvDelivered
			})
			q := n.Event.Queued
			if replyErr != nil || id == 0 || q == nil || q.RequestID != id || len(q.Images) != 1 || len(q.DisplayImages) != 1 || q.DisplayImages[0].Name != "test.png" {
				t.Fatalf("image delivery = %+v after reply %d (%v)", q, id, replyErr)
			}
			data, err := rt.Log.Blobs().Get(q.Images[0].Blob)
			if err != nil || !bytes.Equal(data, pngData.Bytes()) {
				t.Fatalf("delivered image blob did not contain submitted PNG: %v", err)
			}
		})
	}
}

package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
)

func TestReplyFileRefusesIncompleteAndOversizedContent(t *testing.T) {
	for name, tc := range map[string]struct{ declared, sent int }{
		"cut off":   {declared: 1000, sent: 10},
		"oversized": {declared: attachment.MaxBytes + 1, sent: attachment.MaxBytes + 1},
	} {
		t.Run(name, func(t *testing.T) {
			c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(tc.declared))
				_, _ = w.Write(make([]byte, tc.sent))
			}))
			if data, err := c.ReplyFile(t.Context(), "conversation", "run", 0); err == nil || data != nil {
				t.Errorf("ReplyFile = %d bytes, %v; want an error alone", len(data), err)
			}
		})
	}
}

func TestReplyFileCancelledMidwayReturnsNothing(t *testing.T) {
	sent, left := make(chan struct{}), make(chan struct{})
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("partial"))
		_ = http.NewResponseController(w).Flush()
		close(sent)
		<-r.Context().Done()
		close(left)
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-sent
		cancel()
	}()
	if data, err := c.ReplyFile(ctx, "conversation", "run", 0); !errors.Is(err, context.Canceled) || data != nil {
		t.Errorf("ReplyFile = %d bytes, %v; want context.Canceled alone", len(data), err)
	}
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Error("the host still serves the cancelled read")
	}
}

// serve runs handler on a fresh Unix socket and returns a client for it.
func serve(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cbc") //nolint:usetesting // t.TempDir paths on macOS exceed the Unix socket path limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "h.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return New(path)
}

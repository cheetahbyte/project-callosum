//go:build darwin || linux

package web_test

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

func TestUncertainDispatchIsSentOnce(t *testing.T) {
	for _, assistant := range []bool{false, true} {
		name := "conversation"
		if assistant {
			name = "assistant"
		}
		t.Run(name, func(t *testing.T) { uncertainDispatch(t, assistant) })
	}
}

func uncertainDispatch(t *testing.T, assistant bool) {
	t.Helper()
	dir, err := os.MkdirTemp("", "web-sock-") //nolint:usetesting // A Unix socket path on macOS is limited to 103 bytes.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var lc net.ListenConfig
	path := filepath.Join(dir, "h.sock")
	ln, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	host := &http.Server{
		ReadHeaderTimeout: time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			endpoint := "/v1/runs"
			if assistant {
				endpoint = "/v1/local-chats"
			}
			if r.Method != http.MethodPost || r.URL.Path != endpoint || r.Header.Get("Authorization") != "" {
				t.Error("adapter did not issue just a hosted start without browser credentials")
			}
			requests.Add(1)
			panic(http.ErrAbortHandler)
		}),
	}
	t.Cleanup(func() { _ = host.Close() })
	go func() { _ = host.Serve(ln) }()
	c := client.New(path)
	defer c.CloseIdleConnections()
	srv, err := web.Listen(t.Context(), web.Options{Address: "127.0.0.1:0", Source: c})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(); _ = srv.Wait() })
	for _, media := range []string{"application/x-www-form-urlencoded", wire.ContentJSON} {
		body := `{"request_id":"dispatch","conversation_id":"` + strings.Repeat("a", 32) + `","expected_run_id":"` + strings.Repeat("b", 32) + `","prompt":"synthetic message"}`
		path := "/api/continue"
		if assistant {
			path = "/api/assistants/" + strings.Repeat("a", 32) + "/chat"
			body = `{"request_id":"dispatch","prompt":"synthetic message"}`
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", srv.URL())
		req.Header.Set("Content-Type", media)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out wire.ErrorResponse
		decErr := json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if decErr != nil {
			t.Fatal(decErr)
		}
		if media == wire.ContentJSON {
			if resp.StatusCode != http.StatusBadGateway || out.Error.Code != "uncertain" || requests.Load() != 1 {
				t.Fatalf("dispatch = status %d, code %s, count %d; want one uncertain dispatch", resp.StatusCode, out.Error.Code, requests.Load())
			}
		} else if resp.StatusCode != http.StatusUnsupportedMediaType || requests.Load() != 0 {
			t.Fatalf("non-JSON form = status %d, requests %d", resp.StatusCode, requests.Load())
		}
	}
}

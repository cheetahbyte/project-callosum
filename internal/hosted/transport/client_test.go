package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// socketDir returns a short directory for a Unix socket.
func socketDir(t *testing.T) string {
	t.Helper()
	//nolint:usetesting // t.TempDir paths on macOS exceed the 104-byte Unix socket path limit.
	dir, err := os.MkdirTemp("/tmp", "cbc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func listen(t *testing.T, path string) net.Listener {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// serve runs handler on a fresh Unix socket and returns a fast-retrying
// client for it.
func serve(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	path := filepath.Join(socketDir(t), "h.sock")
	ln := listen(t, path)
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return fastClient(path)
}

func fastClient(path string) *Client {
	c := New(path)
	c.backoffMin = time.Millisecond
	c.backoffMax = 4 * time.Millisecond
	return c
}

type recorded struct {
	method, uri, contentType, body string
}

// recorder answers every request with status and reply, reporting what it
// received.
func recorder(t *testing.T, status int, reply any) (http.Handler, <-chan recorded) {
	t.Helper()
	got := make(chan recorded, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- recorded{r.Method, r.RequestURI, r.Header.Get("Content-Type"), string(body)}
		w.Header().Set("Content-Type", wire.ContentJSON)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(reply)
	}), got
}

func TestStartSendsRequestAndDecodesResponse(t *testing.T) {
	reply := wire.StartResponse{Run: wire.Snapshot{RunID: "r1", Status: wire.StatusActive}, Duplicate: true}
	h, got := recorder(t, http.StatusOK, reply)
	c := serve(t, h)

	resp, err := c.Start(t.Context(), wire.StartRequest{RequestID: "req-1", Prompt: "hi", TimeoutMS: 5})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Run.RunID != "r1" || !resp.Duplicate || resp.Run.Status != wire.StatusActive {
		t.Errorf("response = %+v", resp)
	}
	r := <-got
	if r.method != http.MethodPost || r.uri != "/v1/runs" || r.contentType != wire.ContentJSON {
		t.Errorf("request = %+v", r)
	}
	var sent wire.StartRequest
	if err := json.Unmarshal([]byte(r.body), &sent); err != nil {
		t.Fatal(err)
	}
	if want := (wire.StartRequest{RequestID: "req-1", Prompt: "hi", TimeoutMS: 5}); !reflect.DeepEqual(sent, want) {
		t.Errorf("body = %+v", sent)
	}
}

func TestSnapshotAndCancelEscapeRunID(t *testing.T) {
	snap := wire.Snapshot{RunID: "run/1 x", Cursor: 7, Status: wire.StatusStopping, Text: "ab"}
	tests := []struct {
		name, method, uri string
		call              func(*Client) (wire.Snapshot, error)
	}{
		{"snapshot", http.MethodGet, "/v1/runs/run%2F1%20x", func(c *Client) (wire.Snapshot, error) {
			return c.Snapshot(t.Context(), "run/1 x")
		}},
		{"cancel", http.MethodPost, "/v1/runs/run%2F1%20x/cancel", func(c *Client) (wire.Snapshot, error) {
			return c.Cancel(t.Context(), "run/1 x")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, got := recorder(t, http.StatusOK, snap)
			c := serve(t, h)
			res, err := tt.call(c)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res, snap) {
				t.Errorf("snapshot = %+v", res)
			}
			r := <-got
			if r.method != tt.method || r.uri != tt.uri || r.body != "" {
				t.Errorf("request = %+v", r)
			}
		})
	}
}

func TestRefusedRequestsMapToError(t *testing.T) {
	codes := []struct {
		code   wire.ErrorCode
		status int
	}{
		{wire.CodeInvalidRequest, 400},
		{wire.CodeUnknownRun, 404},
		{wire.CodeRequestConflict, 409},
		{wire.CodeBusy, 429},
		{wire.CodeInternal, 500},
		{wire.CodeShuttingDown, 503},
	}
	for _, tt := range codes {
		t.Run(string(tt.code), func(t *testing.T) {
			h, _ := recorder(t, tt.status, wire.ErrorResponse{Error: wire.Error{Code: tt.code, Message: "safe text"}})
			c := serve(t, h)
			_, err := c.Snapshot(t.Context(), "r1")
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want *Error", err)
			}
			if e.Status != tt.status || e.Code != tt.code || e.Message != "safe text" {
				t.Errorf("error = %+v", e)
			}
			if !IsCode(err, tt.code) {
				t.Errorf("IsCode(%v, %s) = false", err, tt.code)
			}
		})
	}
}

func TestUndecodableErrorBodyIsNotEchoed(t *testing.T) {
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "<html>secret-token</html>")
	}))
	_, err := c.Cancel(t.Context(), "r1")
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *Error", err)
	}
	if e.Status != http.StatusBadGateway || e.Code != "" || e.Message == "" {
		t.Errorf("error = %+v", e)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error echoes body: %v", err)
	}
}

func TestNoHostIsUnavailable(t *testing.T) {
	path := filepath.Join(socketDir(t), "none.sock")
	c := New(path)
	_, err := c.Start(t.Context(), wire.StartRequest{RequestID: "a", Prompt: "p"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "no host is serving") {
		t.Errorf("message = %q", err)
	}

	// A stale socket file nobody listens on refuses connections.
	ln := listen(t, path)
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = ln.Close()
	_, err = c.Snapshot(t.Context(), "r1")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("stale socket: err = %v, want ErrUnavailable", err)
	}
}

//go:build darwin || linux

package client

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func toolFrame(cursor uint64, id, phase string, truncated bool) wire.Frame {
	t := &wire.Tool{OperationID: id, Name: "shell", Phase: phase, Truncated: truncated}
	return wire.Frame{Cursor: cursor, Event: &wire.Event{Kind: wire.EventTool, Tool: t}}
}

func paged(seq int64, id, phase string) wire.ToolOperation {
	return wire.ToolOperation{Tool: wire.Tool{OperationID: id, Name: "shell", Phase: phase}, Seq: seq}
}

// The timing between a page and the events around it cannot be forced on a real
// host, so a stub serves the exact order.
func TestTrackMergesPagesWithLateEvents(t *testing.T) {
	snapshot := func(cursor uint64) wire.Frame {
		return wire.Frame{Cursor: cursor, Snapshot: &wire.Snapshot{RunID: "r", Cursor: cursor, Status: wire.StatusActive}}
	}
	streams := [][]wire.Frame{
		{snapshot(1), toolFrame(2, "a", ToolStarted, false), toolFrame(3, "a", ToolRunning, false), toolFrame(4, "b", ToolStarted, false), toolFrame(5, "b", ToolFinished, true)},
		{snapshot(9), {Cursor: 10, Event: &wire.Event{Kind: wire.EventOutcome, Result: &wire.Result{Outcome: "completed"}}}},
	}
	var asked []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runs/r/events", func(w http.ResponseWriter, _ *http.Request) {
		enc := json.NewEncoder(w)
		for _, f := range streams[0] {
			_ = enc.Encode(f) // a failed write fails the test
		}
		streams = streams[1:]
	})
	mux.HandleFunc("GET /v1/runs/r/operations", func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("after")
		asked = append(asked, after)
		var page wire.OperationsResponse
		switch {
		case len(asked) == 1: // "a" finished after the snapshot, and its events are still to come
			page.Operations = []wire.ToolOperation{paged(3, "a", ToolFinished)}
		case after == "3":
			page.Operations, page.Next = []wire.ToolOperation{paged(5, "b", ToolFinished)}, 5
		default:
			page.Operations = []wire.ToolOperation{paged(8, "c", ToolStarted)}
		}
		_ = json.NewEncoder(w).Encode(page) // a failed write fails the test
	})

	c := &Client{}
	c.t = stub(t, mux)
	var state RunState
	err := c.Track(t.Context(), "r", &state, func(f Frame) error {
		if i := indexOperation(state.Tools, "a"); i < 0 || state.Tools[i].Phase != ToolFinished {
			t.Errorf("at cursor %d the finished operation is %+v", f.Cursor, state.Tools)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []ToolOperation{paged(3, "a", ToolFinished), paged(5, "b", ToolFinished), paged(8, "c", ToolUnsettled)}
	want[1].Truncated, want[2].Effect = true, "unknown"
	if !slices.Equal(state.Tools, want) {
		t.Errorf("tools = %+v, want %+v", state.Tools, want)
	}
	if !slices.Equal(asked, []string{"0", "3", "5"}) {
		t.Errorf("pages read after %v, want settled operations skipped", asked)
	}
}

func stub(t *testing.T, handler http.Handler) *transport.Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cbp") //nolint:usetesting // t.TempDir paths on macOS exceed the Unix socket path limit.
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
	return transport.New(path)
}

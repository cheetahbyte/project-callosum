package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func textFrame(cursor uint64, text string) wire.Frame {
	return wire.Frame{Cursor: cursor, Event: &wire.Event{Kind: wire.EventText, Text: text}}
}

func outcomeFrame(cursor uint64) wire.Frame {
	return wire.Frame{Cursor: cursor, Event: &wire.Event{Kind: wire.EventOutcome, Result: &wire.Result{Outcome: "completed"}}}
}

func snapshotFrame(cursor uint64, status wire.Status, text string) wire.Frame {
	s := &wire.Snapshot{RunID: "r1", Cursor: cursor, Status: status, Text: text}
	if status == wire.StatusEnded {
		s.Result = &wire.Result{Outcome: "completed"}
	}
	return wire.Frame{Cursor: cursor, Snapshot: s}
}

func line(t *testing.T, f wire.Frame) string {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// writeStream starts a 200 events response and writes raw, flushed.
func writeStream(w http.ResponseWriter, raw ...string) {
	w.Header().Set("Content-Type", wire.ContentStream)
	w.WriteHeader(http.StatusOK)
	for _, s := range raw {
		_, _ = w.Write([]byte(s))
	}
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
}

// cut closes the connection under the handler, truncating the response.
func cut(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Error("response writer cannot hijack")
		return
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	_ = conn.Close()
}

func writeError(w http.ResponseWriter, status int, code wire.ErrorCode) {
	w.Header().Set("Content-Type", wire.ContentJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(wire.ErrorResponse{Error: wire.Error{Code: code, Message: "m"}})
}

// collect returns an fn that records frames.
func collect(frames *[]wire.Frame) func(wire.Frame) error {
	return func(f wire.Frame) error {
		*frames = append(*frames, f)
		return nil
	}
}

func cursors(frames []wire.Frame) []uint64 {
	out := make([]uint64, len(frames))
	for i, f := range frames {
		out[i] = f.Cursor
	}
	return out
}

func equalCursors(a []uint64, b ...uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestObserveDeliversFramesUntilTheEnd(t *testing.T) {
	tests := []struct {
		name string
		last wire.Frame
	}{
		{"outcome event", outcomeFrame(3)},
		{"ended snapshot", snapshotFrame(3, wire.StatusEnded, "ab")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				// A frame after the end must not be read.
				writeStream(w, line(t, textFrame(1, "a")), line(t, textFrame(2, "b")), line(t, tt.last), line(t, textFrame(4, "late")))
			}))
			var got []wire.Frame
			if err := c.Observe(t.Context(), "r1", After(0), collect(&got)); err != nil {
				t.Fatal(err)
			}
			if !equalCursors(cursors(got), 1, 2, 3) {
				t.Errorf("cursors = %v", cursors(got))
			}
		})
	}
}

func TestObserveSendsAfterOnlyWhenResuming(t *testing.T) {
	tests := []struct {
		name string
		from Position
		uri  string
	}{
		{"latest", Latest(), "/v1/runs/r%2F1/events"},
		{"after zero", After(0), "/v1/runs/r%2F1/events?after=0"},
		{"after", After(18446744073709551615), "/v1/runs/r%2F1/events?after=18446744073709551615"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uris := make(chan string, 1)
			c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				uris <- r.RequestURI
				writeStream(w, line(t, outcomeFrame(1)))
			}))
			if err := c.Observe(t.Context(), "r/1", tt.from, func(wire.Frame) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if got := <-uris; got != tt.uri {
				t.Errorf("uri = %q, want %q", got, tt.uri)
			}
		})
	}
}

func TestObserveReportsBrokenStreamAsDisconnected(t *testing.T) {
	tests := []struct {
		name string
		tail string
		cut  bool
	}{
		{"clean close before the end", "", false},
		{"connection cut", "", true},
		{"connection cut mid-line", `{"cursor":3,"event":{"kind":"te`, true},
		{"close mid-line", `{"cursor":3,"event":{"kind":"te`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeStream(w, line(t, textFrame(1, "a")), line(t, textFrame(2, "b")), tt.tail)
				if tt.cut {
					cut(t, w)
				}
			}))
			var got []wire.Frame
			err := c.Observe(t.Context(), "r1", After(0), collect(&got))
			if !errors.Is(err, ErrDisconnected) {
				t.Fatalf("err = %v, want ErrDisconnected", err)
			}
			if !equalCursors(cursors(got), 1, 2) {
				t.Errorf("cursors = %v", cursors(got))
			}
		})
	}
}

func TestObserveRejectsUnreadableFrames(t *testing.T) {
	tests := []struct {
		name, line string
	}{
		{"malformed", "not json\n"},
		{"both fields", `{"cursor":1,"event":{"kind":"text"},"snapshot":{"run_id":"r1"}}` + "\n"},
		{"neither field", `{"cursor":1}` + "\n"},
		{"oversized", `{"cursor":1,"event":{"kind":"text","text":"` + strings.Repeat("x", 200) + `"}}` + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeStream(w, tt.line)
			}))
			c.maxLine = 128
			called := false
			err := c.Observe(t.Context(), "r1", Latest(), func(wire.Frame) error { called = true; return nil })
			if !errors.Is(err, ErrProtocol) || errors.Is(err, ErrDisconnected) {
				t.Fatalf("err = %v, want ErrProtocol only", err)
			}
			if called {
				t.Error("fn called for an unreadable frame")
			}
		})
	}
}

func TestObserveReturnsFnError(t *testing.T) {
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeStream(w, line(t, textFrame(1, "a")), line(t, outcomeFrame(2)))
	}))
	stop := errors.New("stop")
	if err := c.Observe(t.Context(), "r1", Latest(), func(wire.Frame) error { return stop }); err != stop { //nolint:errorlint // fn's error must be returned unwrapped.
		t.Fatalf("err = %v, want fn's error", err)
	}
}

func TestObserveRefusedIsError(t *testing.T) {
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, wire.CodeUnknownRun)
	}))
	err := c.Observe(t.Context(), "r1", Latest(), func(wire.Frame) error { return nil })
	if !IsCode(err, wire.CodeUnknownRun) {
		t.Fatalf("err = %v, want unknown_run", err)
	}
}

func TestObserveCancelUnblocksStalledStream(t *testing.T) {
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeStream(w, line(t, textFrame(1, "a")))
		<-r.Context().Done()
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	received := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- c.Observe(ctx, "r1", Latest(), func(wire.Frame) error { close(received); return nil })
	}()
	<-received
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Observe did not return after cancel")
	}
}

func TestViewApply(t *testing.T) {
	t.Run("replay", func(t *testing.T) {
		var v View
		for _, f := range []wire.Frame{
			{Cursor: 1, Event: &wire.Event{Kind: wire.EventStarted}},
			{Cursor: 2, Event: &wire.Event{Kind: wire.EventState, State: "streaming"}},
			textFrame(3, "hel"),
			textFrame(4, "lo"),
			outcomeFrame(5),
		} {
			v.Apply(f)
		}
		if v.Text != "hello" || v.State != "streaming" || v.Cursor != 5 || v.Status != wire.StatusEnded ||
			v.Result == nil || v.Result.Outcome != "completed" {
			t.Errorf("view = %+v", v)
		}
	})
	t.Run("snapshot replaces text", func(t *testing.T) {
		var v View
		v.Apply(textFrame(1, "abc"))
		v.Apply(snapshotFrame(5, wire.StatusActive, "xy"))
		v.Apply(textFrame(6, "z"))
		if v.Text != "xyz" || v.Cursor != 6 || v.Status != wire.StatusActive || v.RunID != "r1" {
			t.Errorf("view = %+v", v)
		}
	})
	t.Run("duplicate event ignored", func(t *testing.T) {
		var v View
		v.Apply(textFrame(1, "a"))
		v.Apply(textFrame(2, "b"))
		v.Apply(textFrame(2, "b"))
		if v.Text != "ab" {
			t.Errorf("text = %q", v.Text)
		}
	})
}

// logHost serves a fixed event log, honouring after, and lets each
// connection decide how many frames to send before cutting it.
type logHost struct {
	t      *testing.T
	events []wire.Frame
	// script returns, for connection n (0-based), the number of frames to
	// send before cutting, or -1 for all; or a non-zero status to refuse.
	script func(n int) (frames int, status int)

	mu     sync.Mutex
	afters []string
}

func (h *logHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	n := len(h.afters)
	after := r.URL.Query().Get("after")
	if !r.URL.Query().Has("after") {
		after = "-"
	}
	h.afters = append(h.afters, after)
	h.mu.Unlock()

	frames, status := h.script(n)
	if status != 0 {
		writeError(w, status, wire.CodeUnknownRun)
		return
	}
	start, err := strconv.ParseUint(after, 10, 64)
	if err != nil {
		h.t.Errorf("connection %d: after = %q", n, after)
		return
	}
	var raw []string
	for _, f := range h.events[start:] {
		if frames >= 0 && len(raw) == frames {
			break
		}
		raw = append(raw, line(h.t, f))
	}
	writeStream(w, raw...)
	if frames >= 0 {
		cut(h.t, w)
	}
}

func (h *logHost) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.afters...)
}

func textLog() []wire.Frame {
	return []wire.Frame{textFrame(1, "a"), textFrame(2, "b"), textFrame(3, "c"), textFrame(4, "d"), textFrame(5, "e"), outcomeFrame(6)}
}

func TestFollowResumesAfterDisconnects(t *testing.T) {
	host := &logHost{t: t, events: textLog(), script: func(n int) (int, int) {
		if n < 2 {
			return 2, 0
		}
		return -1, 0
	}}
	c := serve(t, host)
	var shown strings.Builder
	view, err := c.Follow(t.Context(), "r1", After(0), func(f wire.Frame) error {
		if f.Event.Kind == wire.EventText {
			shown.WriteString(f.Event.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.Text != "abcde" || shown.String() != "abcde" || view.Status != wire.StatusEnded || view.Cursor != 6 {
		t.Errorf("view = %+v, shown = %q", view, shown.String())
	}
	if got := strings.Join(host.requests(), ","); got != "0,2,4" {
		t.Errorf("afters = %s, want 0,2,4", got)
	}
}

func TestFollowAdoptsSnapshotOnResume(t *testing.T) {
	var mu sync.Mutex
	var afters []string
	c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		afters = append(afters, r.URL.RawQuery)
		n := len(afters)
		mu.Unlock()
		if n == 1 {
			writeStream(w, line(t, snapshotFrame(2, wire.StatusActive, "ab")), line(t, textFrame(3, "c")))
			cut(t, w)
			return
		}
		// Event 3 is no longer retained: the host falls back to a snapshot.
		writeStream(w, line(t, snapshotFrame(5, wire.StatusActive, "abcde")), line(t, outcomeFrame(6)))
	}))
	view, err := c.Follow(t.Context(), "r1", Latest(), func(wire.Frame) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if view.Text != "abcde" || view.Result == nil || view.Cursor != 6 {
		t.Errorf("view = %+v", view)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(afters, ",") != ",after=3" {
		t.Errorf("queries = %q", afters)
	}
}

func TestFollowStopsWhenHostForgotTheRun(t *testing.T) {
	host := &logHost{t: t, events: textLog(), script: func(n int) (int, int) {
		if n == 0 {
			return 2, 0
		}
		return 0, http.StatusNotFound // restarted: in-memory state is gone
	}}
	c := serve(t, host)
	view, err := c.Follow(t.Context(), "r1", After(0), func(wire.Frame) error { return nil })
	if !IsCode(err, wire.CodeUnknownRun) {
		t.Fatalf("err = %v, want unknown_run", err)
	}
	if view.Text != "ab" {
		t.Errorf("view text = %q", view.Text)
	}
	if got := host.requests(); len(got) != 2 {
		t.Errorf("requests = %v, want exactly 2", got)
	}
}

func TestFollowReturnsFnError(t *testing.T) {
	host := &logHost{t: t, events: textLog(), script: func(int) (int, int) { return -1, 0 }}
	c := serve(t, host)
	stop := errors.New("stop")
	_, err := c.Follow(t.Context(), "r1", After(0), func(f wire.Frame) error {
		if f.Cursor == 2 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want fn's error", err)
	}
	if got := host.requests(); len(got) != 1 {
		t.Errorf("requests = %v, want 1", got)
	}
}

func TestFollowGivesUpWhileHostStaysDown(t *testing.T) {
	t.Run("no socket", func(t *testing.T) {
		c := fastClient(filepath.Join(socketDir(t), "none.sock"))
		c.maxAttempts = 3
		_, err := c.Follow(t.Context(), "r1", Latest(), func(wire.Frame) error { return nil })
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
	t.Run("connections dropped", func(t *testing.T) {
		path := filepath.Join(socketDir(t), "h.sock")
		ln := listen(t, path)
		t.Cleanup(func() { _ = ln.Close() })
		var mu sync.Mutex
		accepted := 0
		go func() {
			for {
				conn, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				mu.Lock()
				accepted++
				mu.Unlock()
				_ = conn.Close()
			}
		}()
		c := fastClient(path)
		c.maxAttempts = 4
		_, err := c.Follow(t.Context(), "r1", Latest(), func(wire.Frame) error { return nil })
		if !errors.Is(err, ErrDisconnected) {
			t.Fatalf("err = %v, want ErrDisconnected", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if accepted != 4 {
			t.Errorf("connections = %d, want 4", accepted)
		}
	})
}

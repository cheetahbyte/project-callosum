package hosted

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

func TestRevokedEventsStreamDiscardsPendingFrames(t *testing.T) {
	log := newEventLog(8, 1024)
	log.runID = "run"
	log.append(wire.Event{Kind: wire.EventText, Text: "first frame"})
	log.append(wire.Event{Kind: wire.EventText, Text: "pending frame"})
	log.append(wire.Event{Kind: wire.EventOutcome, Result: &wire.Result{Outcome: "completed"}})
	h := &Host{
		opts: Options{WriteTimeout: time.Second},
		runs: map[string]*run{"run": {log: log}},
	}
	mux := h.mux()
	writes := make(chan int, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithCancelCause(req.Context())
		defer cancel(nil)
		rw := &revokeOnWrite{ResponseWriter: w, cancel: cancel}
		defer func() { writes <- rw.writes }()
		mux.ServeHTTP(rw, req.WithContext(ctx))
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/runs/run/events?after=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if len(body) != 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("revoked events stream returned %q, %v; want abrupt disconnect without pending frames", body, err)
	}
	select {
	case n := <-writes:
		if n != 1 {
			t.Errorf("stream attempted %d frame writes; want only the first", n)
		}
	case <-ctx.Done():
		t.Fatal("events handler did not return after revocation")
	}
}

// revokeOnWrite revokes during the first frame write, after net/http has
// buffered it but before the stream can write the remaining frames or flush.
type revokeOnWrite struct {
	http.ResponseWriter
	cancel context.CancelCauseFunc
	writes int
}

func (w *revokeOnWrite) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *revokeOnWrite) Write(p []byte) (int, error) {
	w.writes++
	n, err := w.ResponseWriter.Write(p)
	w.cancel(remote.ErrRevoked)
	return n, err
}

func TestRevokedSubscriptionDiscardsDequeuedMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		ctx, cancel := context.WithCancelCause(req.Context())
		s := &subscriber{
			h: &Host{opts: Options{WriteTimeout: time.Second}}, conn: conn,
			out: make(chan wire.ServerMessage, 1), ctx: ctx, cancel: cancel,
		}
		s.out <- wire.ServerMessage{Type: wire.MessageRuns}
		cancel(remote.ErrRevoked)
		// Force the data arm of write's select: both the queue and Done
		// are ready and Go is allowed to pick either.
		s.writeMessage(<-s.out)
		s.close()
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, srv.URL, nil)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	var msg wire.ServerMessage
	if err := wsjson.Read(ctx, conn, &msg); websocket.CloseStatus(err) != wire.CloseRevoked {
		t.Fatalf("first output after revocation = %s, %v; want revoked close without queued output", msg.Type, err)
	}
}

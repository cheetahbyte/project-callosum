package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/host"
	"github.com/cheetahbyte/soma/pkg/wire"
)

type lifecycleSession struct {
	terminalSession
	events string
}

func (c *lifecycleSession) Leave() { c.events += "leave " }

func TestCloseSessionLeavesBeforeCancelling(t *testing.T) {
	c := new(lifecycleSession)
	a := attachUI{client: c, endSession: func() { c.events += "cancel" }}
	a.closeSession()
	if c.events != "leave cancel" {
		t.Fatalf("got %q", c.events)
	}
}

func openOwned(t *testing.T) openedSession {
	t.Helper()
	// Socket paths are short, unlike those of t.TempDir on macOS.
	root, err := os.MkdirTemp("", "axon")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("AXON_HOME", root)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
		if r.URL.Path == "/v1/upstreams" {
			_ = json.NewEncoder(w).Encode(wire.Upstreams{Upstreams: []string{"test"}})
			return
		}
		_ = json.NewEncoder(w).Encode(wire.Info{Models: []config.ModelInfo{{ID: "model"}}})
	}))
	t.Cleanup(srv.Close)
	if err := config.SaveConnection(root, srv.URL, "token", "test/model"); err != nil {
		t.Fatal(err)
	}
	// The default search indexes into HOME in the background.
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"search":"builtin"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r := openAxonSession(ctx, sessionTarget{dir: t.TempDir()})
	if r.owned != nil {
		t.Cleanup(func() { _ = r.owned.Stop() })
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.owned == nil {
		t.Fatal("a new session is not hosted by this process")
	}
	return r
}

func ended(h sessionHost) bool {
	select {
	case <-h.Done():
		return true
	default:
		return false
	}
}

func awaitEnd(t *testing.T, h sessionHost) {
	t.Helper()
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the runtime did not end")
	}
}

func TestOwnedHostOutlivesItsConnectionUntilReleased(t *testing.T) {
	r := openOwned(t)
	r.client.Leave()
	if ended(r.owned) {
		t.Fatal("leaving ended the runtime")
	}
	next := r.owned.Reconnect(t.Context())
	if next.err != nil {
		t.Fatal(next.err)
	}
	if next.owned != r.owned || next.hello.State.SessionID != r.hello.State.SessionID {
		t.Fatal("reconnected to a different runtime")
	}
	next.owned.Release()
	if _, err := next.client.State(t.Context()); err != nil {
		t.Fatalf("release ended a runtime with a client: %v", err)
	}
	next.client.Leave()
	awaitEnd(t, r.owned)
}

func TestDiscardStopsOnlyANewlyStartedHost(t *testing.T) {
	r := openOwned(t)
	again := r.owned.Reconnect(t.Context())
	if again.err != nil {
		t.Fatal(again.err)
	}
	again.discard(sessionTarget{owned: r.owned})
	if ended(r.owned) {
		t.Fatal("an abandoned rejoin stopped the runtime")
	}
	r.discard(sessionTarget{})
	if !ended(r.owned) {
		t.Fatal("an abandoned start left its runtime running")
	}
}

func TestPeerJoinsLiveHostWithoutOwningIt(t *testing.T) {
	r := openOwned(t)
	id := r.hello.State.SessionID
	if _, ok := host.Lookup(config.Root(), id); !ok {
		t.Fatal("the session has no live host")
	}
	peer := openAxonSession(t.Context(), sessionTarget{resume: id})
	if peer.err != nil {
		t.Fatal(peer.err)
	}
	if peer.owned != nil {
		t.Fatal("a joined session claims to own the host")
	}
	if n := r.owned.Peers(r.hello.ClientID); n != 1 {
		t.Fatalf("peers = %d, want 1", n)
	}
	peer.client.Leave()
	if ended(r.owned) {
		t.Fatal("a leaving peer ended the runtime")
	}
}

func TestLeaveShutsDownCommandRuntime(t *testing.T) {
	log := filepath.Join(t.TempDir(), "requests")
	script := `n=1; while read -r line; do printf '%s\n' "$line" >>"$0"; printf '{"id":%d,"result":{"version":1,"state":{}}}\n' $n; n=$((n+1)); done`
	r := openAxonSession(t.Context(), sessionTarget{command: []string{"/bin/sh", "-c", script, log}})
	if r.client != nil {
		defer func() { _ = r.client.Close() }()
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	r.client.Leave()
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"shutdown"`) || strings.Contains(string(got), `"detach"`) {
		t.Fatalf("requests:\n%s", got)
	}
}

type fakeHost struct {
	sessionHost
	done  chan struct{}
	calls string
}

func (h *fakeHost) Done() <-chan struct{} { return h.done }
func (h *fakeHost) Release()              { h.calls += "release"; close(h.done) }
func (h *fakeHost) Stop() error           { h.calls += "stop"; close(h.done); return nil }

func TestReleaseOwnedStopsOnlyWhenAsked(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for stop, want := range map[bool]string{false: "release", true: "stop"} {
		h := &fakeHost{done: make(chan struct{})}
		a := attachUI{owned: h, stopOwned: stop}
		if rt, _ := a.releaseOwned(); rt != nil {
			t.Errorf("stop %v: an ended runtime is still held", stop)
		}
		if h.calls != want {
			t.Errorf("stop %v: got %q, want %q", stop, h.calls, want)
		}
	}
}

func TestRejoinOnlyWhileOwnedHostServes(t *testing.T) {
	h := &fakeHost{done: make(chan struct{})}
	a := attachUI{owned: h}
	if !a.rejoinOwned() || a.switchTo == nil || !a.switchTo.rejoin {
		t.Fatal("a dropped connection did not rejoin the live runtime")
	}
	close(h.done)
	a.switchTo = nil
	if a.rejoinOwned() || a.switchTo != nil {
		t.Fatal("rejoined an ended runtime")
	}
}

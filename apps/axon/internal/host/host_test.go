package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/rpc"
)

func TestLockExclusive(t *testing.T) {
	home := t.TempDir()
	l1, err := AcquireLock(home, "sess-1")
	if err != nil {
		t.Fatalf("AcquireLock 1: %v", err)
	}
	defer l1.Release()

	if _, err := AcquireLock(home, "sess-1"); err != ErrAlreadyHosted {
		t.Fatalf("expected ErrAlreadyHosted, got %v", err)
	}

	l1.Release()
	l2, err := AcquireLock(home, "sess-1")
	if err != nil {
		t.Fatalf("AcquireLock after release: %v", err)
	}
	l2.Release()
}

func TestLookupAndStaleCleanup(t *testing.T) {
	home := t.TempDir()
	sock := filepath.Join(home, "fake.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	live := Info{
		SessionID: "sess-live",
		Cwd:       "/tmp/proj",
		PID:       os.Getpid(),
		Socket:    sock,
		StartedAt: time.Now().UTC(),
		Running:   true,
		Clients:   []rpc.ClientInfo{{ID: "c1", Kind: "tui"}},
	}
	if err := WriteInfo(home, live); err != nil {
		t.Fatalf("WriteInfo live: %v", err)
	}
	stale := Info{
		SessionID: "sess-stale",
		Cwd:       "/tmp/proj",
		PID:       999999, // dead PID
		Socket:    filepath.Join(home, "dead.sock"),
		StartedAt: time.Now().UTC(),
	}
	if err := WriteInfo(home, stale); err != nil {
		t.Fatalf("WriteInfo stale: %v", err)
	}

	got, ok := Lookup(home, "sess-live")
	if !ok || got.SessionID != "sess-live" || len(got.Clients) != 1 || got.Clients[0].Kind != "tui" {
		t.Fatalf("unexpected live lookup: ok=%v got=%+v", ok, got)
	}

	if _, ok := Lookup(home, "sess-stale"); ok {
		t.Fatal("expected stale session not to be found")
	}
	if _, err := os.Stat(metaPath(home, "sess-stale")); !os.IsNotExist(err) {
		t.Fatalf("expected stale metadata to be removed, err=%v", err)
	}

	list, err := List(home)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].SessionID != "sess-live" {
		t.Fatalf("unexpected List: %+v", list)
	}
}

func TestSocketPathLengthBound(t *testing.T) {
	longHome := filepath.Join("/tmp", strings.Repeat("a", 90))
	p := SocketPath(longHome, "0123456789abcdef")
	if len(p) > 100 {
		t.Fatalf("SocketPath exceeded 100 bytes: len=%d path=%q", len(p), p)
	}
}

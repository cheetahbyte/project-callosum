//go:build unix

package localtools_test

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

func TestGuidanceSkipsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "AGENTS.md"), 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	ws := open(t, dir)

	done := make(chan localtools.Guidance, 1)
	go func() { done <- ws.Guidance() }()
	select {
	case g := <-done:
		if g.Loaded() || g.Skipped != localtools.SkipNotRegular {
			t.Errorf("Guidance() = %+v, want skipped as not a regular file", g)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Guidance blocked on a FIFO")
	}
}

func TestRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	ws := open(t, dir)

	done := make(chan struct{})
	go func() {
		defer close(done)
		wantErr(t, ws, "read", `{"path":"pipe"}`, "not a regular file")
		wantErr(t, ws, "list", `{"path":"pipe"}`, "not a directory")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("call on a FIFO blocked")
	}

	r := mustList(t, ws, `{"path":"."}`)
	if len(r.Entries) != 1 || r.Entries[0].Type != "other" {
		t.Errorf("FIFO entry = %+v", r.Entries)
	}
}

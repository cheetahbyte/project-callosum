//go:build darwin || linux

package localtools_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

func startChildrenUntilCleanup(t *testing.T) {
	t.Helper()
	stop := make(chan struct{})
	var children sync.WaitGroup
	t.Cleanup(func() {
		close(stop)
		children.Wait()
	})
	for range 8 {
		children.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if err := exec.Command("true").Run(); err != nil { //nolint:noctx // each child exits at once and is awaited before the test ends
					t.Error(err)
					return
				}
			}
		})
	}
}

func TestClosedWorkspaceIsFreeWhileOtherProcessesStart(t *testing.T) {
	dir := t.TempDir()
	startChildrenUntilCleanup(t)
	for i := range 2000 {
		ws, err := localtools.OpenExclusive(dir)
		if err != nil {
			t.Fatalf("open %d after the previous writer closed: %v", i, err)
		}
		if err := ws.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFinishedEditFreesTheWorkspaceWhileOtherProcessesStart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := localtools.OpenEditable(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	startChildrenUntilCleanup(t)
	current, next := "a", "b"
	for i := range 300 {
		out, err := ws.Call(t.Context(), "read", json.RawMessage(`{"path":"a.txt"}`))
		if err != nil {
			t.Fatal(err)
		}
		var read struct {
			Revision string `json:"revision"`
		}
		if err = json.Unmarshal([]byte(out), &read); err != nil {
			t.Fatal(err)
		}
		args, err := json.Marshal(map[string]string{"path": "a.txt", "revision": read.Revision, "old": current, "new": next})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ws.Call(t.Context(), "edit", args); err != nil {
			t.Fatalf("edit %d after the previous edit finished: %v", i, err)
		}
		current, next = next, current
	}
}

//go:build darwin || linux

package dirwatch_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/dirwatch"
)

func TestStoppingAWatchLeavesOtherFilesOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for range 2000 {
				f, err := os.Open(path) //nolint:gosec // G304: the test's own file.
				if err != nil {
					t.Errorf("open: %v", err)
					return
				}
				_, statErr := f.Stat()
				if err = f.Close(); statErr != nil || err != nil {
					t.Errorf("another file was closed: %v, %v", statErr, err)
					return
				}
			}
		})
		workers.Go(func() {
			for range 500 {
				ctx, cancel := context.WithCancel(t.Context())
				changes, ok := dirwatch.Watch(ctx, dir)
				cancel()
				if !ok {
					t.Error("the directory cannot be watched")
					return
				}
				for range changes {
				}
			}
		})
	}
	workers.Wait()
}

func TestWatchReportsAChangeAndEnds(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	changes, ok := dirwatch.Watch(ctx, dir)
	if !ok {
		t.Fatal("the directory cannot be watched")
	}
	if err := os.WriteFile(filepath.Join(dir, "new"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	limit := time.After(10 * time.Second)
	select {
	case _, open := <-changes:
		if !open {
			t.Fatal("the watch ended by itself")
		}
	case <-limit:
		t.Fatal("the change was not reported")
	}
	cancel()
	for {
		select {
		case _, open := <-changes:
			if !open {
				return
			}
		case <-limit:
			t.Fatal("the watch did not end")
		}
	}
}

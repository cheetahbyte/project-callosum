// Package filelock serializes the read-modify-write of one file across every
// agent in the process, parent and subagents alike.
package filelock

import (
	"path/filepath"
	"sync"
)

type entry struct {
	mu   sync.Mutex
	refs int
}

var (
	mu    sync.Mutex
	locks = map[string]*entry{}
)

// Lock holds a process-wide lock for the absolute path until unlock is called.
func Lock(path string) (unlock func()) {
	path = filepath.Clean(path)
	mu.Lock()
	e := locks[path]
	if e == nil {
		e = &entry{}
		locks[path] = e
	}
	e.refs++
	mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(locks, path)
		}
		mu.Unlock()
	}
}

//go:build linux

package dirwatch

import (
	"context"
	"os"
	"syscall"
)

func Watch(ctx context.Context, paths ...string) (<-chan struct{}, bool) {
	if len(paths) == 0 {
		return nil, false
	}
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return nil, false
	}
	mask := uint32(syscall.IN_MODIFY | syscall.IN_MOVED_TO | syscall.IN_CREATE | syscall.IN_CLOSE_WRITE | syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF)
	watched := 0
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, addErr := syscall.InotifyAddWatch(fd, p, mask); addErr == nil {
			watched++
		}
	}
	if watched == 0 {
		_ = syscall.Close(fd)
		return nil, false
	}
	f := os.NewFile(uintptr(fd), "inotify")
	notify := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = f.Close()
		case <-done:
		}
	}()
	go func() {
		defer close(done)
		defer close(notify)
		defer func() { _ = f.Close() }()
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			if n > 0 {
				select {
				case notify <- struct{}{}:
				default:
				}
			}
		}
	}()
	return notify, true
}

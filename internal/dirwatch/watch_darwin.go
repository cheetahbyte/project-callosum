//go:build darwin

package dirwatch

import (
	"context"
	"os"
	"syscall"
)

func Watch(ctx context.Context, paths ...string) (<-chan struct{}, bool) {
	stopped, stop, err := os.Pipe()
	if err != nil {
		return nil, false
	}
	stopFD := int(stopped.Fd())
	kq, fds, ok := openKqueue(paths, stopFD)
	if !ok {
		_ = stopped.Close()
		_ = stop.Close()
		return nil, false
	}
	notify := make(chan struct{}, 1)
	release := context.AfterFunc(ctx, func() { _ = stop.Close() })
	go func() {
		defer close(notify)
		defer func() {
			if release() {
				_ = stop.Close()
			}
			_ = stopped.Close()
			closeAll(kq, fds)
		}()
		runKqueueLoop(kq, stopFD, notify)
	}()
	return notify, true
}

func openKqueue(paths []string, stopFD int) (int, []int, bool) {
	if len(paths) == 0 {
		return -1, nil, false
	}
	kq, err := syscall.Kqueue()
	if err != nil {
		return -1, nil, false
	}
	fds, changes := openVnodes(paths)
	if len(fds) == 0 {
		_ = syscall.Close(kq)
		return -1, nil, false
	}
	changes = append(changes, syscall.Kevent_t{
		Ident:  uint64(stopFD), //nolint:gosec // G115: file descriptors are non-negative.
		Filter: syscall.EVFILT_READ,
		Flags:  syscall.EV_ADD,
	})
	if _, err := syscall.Kevent(kq, changes, nil, nil); err != nil {
		closeAll(kq, fds)
		return -1, nil, false
	}
	return kq, fds, true
}

func openVnodes(paths []string) ([]int, []syscall.Kevent_t) {
	var fds []int
	var changes []syscall.Kevent_t
	for _, p := range paths {
		if p == "" {
			continue
		}
		fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		fds = append(fds, fd)
		changes = append(changes, syscall.Kevent_t{
			Ident:  uint64(fd), //nolint:gosec // G115: file descriptor from syscall.Open is non-negative.
			Filter: syscall.EVFILT_VNODE,
			Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
			Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_RENAME | syscall.NOTE_DELETE | syscall.NOTE_ATTRIB,
		})
	}
	return fds, changes
}

func closeAll(kq int, fds []int) {
	_ = syscall.Close(kq)
	for _, fd := range fds {
		_ = syscall.Close(fd)
	}
}

func runKqueueLoop(kq, stopFD int, notify chan<- struct{}) {
	events := make([]syscall.Kevent_t, 8)
	for {
		n, err := syscall.Kevent(kq, nil, events, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return
		}
		for _, event := range events[:n] {
			if event.Filter == syscall.EVFILT_READ && event.Ident == uint64(stopFD) { //nolint:gosec // G115: file descriptors are non-negative.
				return
			}
		}
		if n > 0 {
			select {
			case notify <- struct{}{}:
			default:
			}
		}
	}
}

package tui

import (
	"golang.org/x/sys/unix"
)

// keyReader decodes keys from a terminal's file descriptor in one goroutine.
// Unlike ReadKeys, it can stop reading while another program, such as an
// editor, uses the terminal: it waits in select(2) on the descriptor and on
// a wake pipe, never with a timeout, and reads only what select reports.
type keyReader struct {
	fd           int
	wakeR, wakeW int
	ch           chan Key
	paused       chan struct{} // the goroutine stopped reading
	resume       chan struct{}
	isPaused     bool // touched only by the goroutine that calls pause and resume
}

func newKeyReader(fd int) (*keyReader, error) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		return nil, err
	}
	unix.CloseOnExec(p[0])
	unix.CloseOnExec(p[1])
	r := &keyReader{
		fd:     fd,
		wakeR:  p[0],
		wakeW:  p[1],
		ch:     make(chan Key, 16),
		paused: make(chan struct{}),
		resume: make(chan struct{}),
	}
	go r.run()
	return r, nil
}

func (r *keyReader) run() {
	defer close(r.ch)
	var d keyDecoder
	buf := make([]byte, 4096)
	for {
		woken, err := r.wait()
		if err != nil {
			for _, k := range d.feed(nil, true) {
				r.ch <- k
			}
			return
		}
		if woken {
			var b [1]byte
			_, _ = unix.Read(r.wakeR, b[:])
			r.paused <- struct{}{}
			<-r.resume
			continue
		}
		n, err := unix.Read(r.fd, buf)
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		end := err != nil || n == 0
		for _, k := range d.feed(buf[:max(n, 0)], end) {
			r.ch <- k
		}
		if end {
			return
		}
	}
}

// wait blocks until the descriptor can be read or pause wrote to the wake
// pipe, and reports the latter, which wins when both are ready.
func (r *keyReader) wait() (woken bool, err error) {
	for {
		var set unix.FdSet
		set.Zero()
		set.Set(r.fd)
		set.Set(r.wakeR)
		_, err := unix.Select(max(r.fd, r.wakeR)+1, &set, nil, nil, nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return false, err
		}
		return set.IsSet(r.wakeR), nil
	}
}

// pause stops the reading and returns once nothing reads the descriptor any
// more. Keys decoded before that and not yet received from ch are returned,
// in order, since the goroutine may be waiting to send them.
func (r *keyReader) pause() []Key {
	if r.isPaused {
		return nil
	}
	_, _ = unix.Write(r.wakeW, []byte{0})
	var held []Key
	for {
		select {
		case <-r.paused:
			r.isPaused = true
			return held
		case k, ok := <-r.ch:
			if !ok {
				return held
			}
			held = append(held, k)
		}
	}
}

// resumeReading lets a paused reader read again.
func (r *keyReader) resumeReading() {
	if r.isPaused {
		r.isPaused = false
		r.resume <- struct{}{}
	}
}

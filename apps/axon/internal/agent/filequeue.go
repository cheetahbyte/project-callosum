package agent

import (
	"context"
	"sync"
)

// fileLock is the queue of calls that write one path, oldest first.
type fileLock struct {
	queue []*fileTicket
}

type fileTicket struct {
	turn     chan struct{} // closed when the ticket reaches the head; nil for a ticket that started there
	finished bool
}

// lockFile queues a writer of path behind the earlier ones. The caller waits for
// prev (nil: no one before it) and calls release when done or giving up; a writer
// that gives up leaves only at the head, so later writers still wait for earlier ones.
func (a *Agent) lockFile(path string) (prev <-chan struct{}, release func()) {
	t := &fileTicket{}
	a.fileMu.Lock()
	e := a.files[path]
	if e == nil {
		e = &fileLock{}
		a.files[path] = e
	}
	if len(e.queue) > 0 {
		t.turn = make(chan struct{})
		prev = t.turn
	}
	e.queue = append(e.queue, t)
	a.fileMu.Unlock()
	return prev, func() {
		a.fileMu.Lock()
		defer a.fileMu.Unlock()
		if t.finished {
			return
		}
		t.finished = true
		for len(e.queue) > 0 && e.queue[0].finished {
			e.queue[0] = nil
			e.queue = e.queue[1:]
			if len(e.queue) > 0 && e.queue[0].turn != nil {
				close(e.queue[0].turn)
			}
		}
		if len(e.queue) == 0 {
			delete(a.files, path)
		}
	}
}

// batchOrder makes a batch's file reservations in input order as each call learns
// its final path after PreToolUse, so writers of one path keep input order
// whatever the hooks' latency, and other calls don't wait.
type batchOrder struct {
	a     *Agent
	mu    sync.Mutex
	next  int // the first call whose reservation is not made yet
	slots []batchSlot
}

type batchSlot struct {
	decided bool
	path    string // "" for a call that writes no file
	made    chan struct{}
	prev    <-chan struct{}
	release func()
	gone    bool // the call gave up before its reservation was made
}

func newBatchOrder(a *Agent, n int) *batchOrder {
	o := &batchOrder{a: a, slots: make([]batchSlot, n)}
	for i := range o.slots {
		o.slots[i].made = make(chan struct{})
	}
	return o
}

// decide records the path of call i, once, and makes every reservation
// whose earlier calls have all decided.
func (o *batchOrder) decide(i int, path string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.slots[i].decided {
		return
	}
	o.slots[i].decided, o.slots[i].path = true, path
	for ; o.next < len(o.slots) && o.slots[o.next].decided; o.next++ {
		s := &o.slots[o.next]
		s.release = func() {}
		if s.path != "" {
			s.prev, s.release = o.a.lockFile(s.path)
			if s.gone {
				s.release()
			}
		}
		close(s.made)
	}
}

// reserve decides call i's path and waits until its reservation is made.
// ok is false when ctx ended first; the reservation is then given up.
func (o *batchOrder) reserve(ctx context.Context, i int, path string) (prev <-chan struct{}, release func(), ok bool) {
	o.decide(i, path)
	s := &o.slots[i]
	select {
	case <-s.made:
		return s.prev, s.release, true
	case <-ctx.Done():
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	select {
	case <-s.made:
		s.release()
	default:
		s.gone = true
	}
	return nil, func() {}, false
}

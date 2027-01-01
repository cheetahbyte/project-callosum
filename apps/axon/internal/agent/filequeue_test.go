package agent

import (
	"context"
	"testing"
)

func queueAgent() *Agent { return &Agent{files: map[string]*fileLock{}} }

func ready(c <-chan struct{}) bool {
	if c == nil {
		return true
	}
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// B gives up while A writes; C, queued behind B, must still wait for A.
func TestLockFileCancelledWaiterKeepsOrder(t *testing.T) {
	a := queueAgent()
	prevA, releaseA := a.lockFile("f")
	prevB, releaseB := a.lockFile("f")
	prevC, releaseC := a.lockFile("f")
	if !ready(prevA) || ready(prevB) || ready(prevC) {
		t.Fatalf("ready A %v, B %v, C %v; want only A", ready(prevA), ready(prevB), ready(prevC))
	}
	releaseB()
	if ready(prevC) {
		t.Fatal("C may start while A still writes, because B gave up")
	}
	releaseA()
	if !ready(prevC) {
		t.Fatal("C still waits after A finished and B gave up")
	}
	releaseC()
	if len(a.files) != 0 {
		t.Errorf("%d paths still queued after every release", len(a.files))
	}
}

// Calls 0 and 1 write other paths before PreToolUse and one path after it;
// call 1's hook answers first. Call 2 writes nothing.
func TestBatchOrderReservesFinalPathsInInputOrder(t *testing.T) {
	a := queueAgent()
	o := newBatchOrder(a, 4)
	o.decide(2, "")
	o.decide(1, "f")
	o.decide(3, "g")
	for i := range o.slots {
		if ready(o.slots[i].made) {
			t.Fatalf("reservation %d was made before call 0 decided", i)
		}
	}
	prev0, release0, ok := o.reserve(context.Background(), 0, "f")
	if !ok || !ready(prev0) {
		t.Fatal("call 0 waits although it is first")
	}
	prev1, release1, _ := o.reserve(context.Background(), 1, "")
	prev3, release3, _ := o.reserve(context.Background(), 3, "")
	if ready(prev1) || !ready(prev3) {
		t.Fatalf("ready call 1 %v, call 3 %v; want only call 3, which writes another path", ready(prev1), ready(prev3))
	}
	release0()
	if !ready(prev1) {
		t.Fatal("call 1 still waits after call 0 finished")
	}
	release1()
	release3()
	if len(a.files) != 0 {
		t.Errorf("%d paths still queued after every release", len(a.files))
	}
}

// Call 1 gives up before its reservation is made; call 2 must still wait for call 0.
func TestBatchOrderGivingUpKeepsOrder(t *testing.T) {
	a := queueAgent()
	o := newBatchOrder(a, 3)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, ok := o.reserve(cancelled, 1, "f"); ok {
		t.Fatal("call 1 got a reservation after its context ended")
	}
	o.decide(2, "f")
	prev0, release0, _ := o.reserve(context.Background(), 0, "f")
	prev2, release2, _ := o.reserve(context.Background(), 2, "f")
	if !ready(prev0) || ready(prev2) {
		t.Fatalf("ready call 0 %v, call 2 %v; want only call 0", ready(prev0), ready(prev2))
	}
	release0()
	if !ready(prev2) {
		t.Fatal("call 2 still waits after call 0 finished and call 1 gave up")
	}
	release2()
	if len(a.files) != 0 {
		t.Errorf("%d paths still queued after every release", len(a.files))
	}
}

func TestLockFileReleasesInOrder(t *testing.T) {
	a := queueAgent()
	_, releaseA := a.lockFile("f")
	prevB, releaseB := a.lockFile("f")
	prevC, releaseC := a.lockFile("f")
	prevD, releaseD := a.lockFile("f")
	prevOther, releaseOther := a.lockFile("g")
	if !ready(prevOther) {
		t.Fatal("a writer of another path waits")
	}
	releaseD()
	releaseC()
	if ready(prevB) || ready(prevC) || ready(prevD) {
		t.Fatal("a writer passed A while A still writes")
	}
	releaseA()
	if !ready(prevB) {
		t.Fatal("B still waits after A finished")
	}
	releaseB()
	releaseB()
	releaseOther()
	if len(a.files) != 0 {
		t.Errorf("%d paths still queued after every release", len(a.files))
	}
}

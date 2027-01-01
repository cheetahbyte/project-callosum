package codemode

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestWarningsCloseTakesLines(t *testing.T) {
	w := &warnings{}
	ctx := context.WithValue(context.Background(), warnKey{}, w)
	Warn(ctx, "one")
	if got := w.close(); len(got) != 1 || got[0] != "one" {
		t.Fatalf("close = %v, want [one]", got)
	}
	Warn(ctx, "late")
	if w.lines != nil {
		t.Errorf("the closed sink still holds %v", w.lines)
	}
	if got := w.close(); len(got) != 0 {
		t.Errorf("a second close = %v, want nothing", got)
	}
}

// A call that ignores cancellation leaves the script at stop; its late result
// is dropped, and wait returns once it ends.
func TestDispatcherAbandonsBlockedCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &dispatcher{ctx: ctx}
	release := make(chan struct{})
	stop := make(chan struct{})
	returned := make(chan bool, 1)
	go func() {
		_, ok := d.run(stop, func(context.Context, Host) hostResult {
			<-release
			return hostResult{count: 1}
		})
		returned <- ok
	}()
	if r, ok := d.run(stop, func(context.Context, Host) hostResult { return hostResult{count: 2} }); !ok || r.count != 2 {
		t.Fatalf("a call that returns gave %+v, %v", r, ok)
	}
	close(stop)
	cancel()
	select {
	case ok := <-returned:
		if ok {
			t.Error("the blocked call reported a result after stop")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not release the script from a blocked call")
	}
	waited := make(chan struct{})
	go func() {
		d.wait()
		close(waited)
	}()
	close(release)
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("wait did not return after the blocked call ended")
	}
}

func TestDispatcherSkipsCallsAfterStop(t *testing.T) {
	d := &dispatcher{ctx: context.Background()}
	stop := make(chan struct{})
	close(stop)
	ran := false
	if _, ok := d.run(stop, func(context.Context, Host) hostResult { ran = true; return hostResult{} }); ok || ran {
		t.Errorf("run after stop: ok %v, started %v; want neither", ok, ran)
	}
}

// A call that ignores cancellation holds wait for callWaitOnEnd at most; once
// the test releases it, it ends and a later wait returns at once.
func TestDispatcherWaitGivesUpOnIgnoredCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		d := &dispatcher{ctx: ctx}
		stop := make(chan struct{})
		release := make(chan struct{})
		started := make(chan struct{})
		ended := make(chan struct{})
		go func() {
			d.run(stop, func(context.Context, Host) hostResult {
				defer close(ended)
				close(started)
				<-release
				return hostResult{count: 1}
			})
		}()
		<-started
		close(stop)
		cancel()
		began := time.Now()
		d.wait()
		if took := time.Since(began); took != callWaitOnEnd {
			t.Errorf("wait took %s, want %s", took, callWaitOnEnd)
		}
		close(release)
		<-ended
		began = time.Now()
		d.wait()
		if took := time.Since(began); took != 0 {
			t.Errorf("wait after the call ended took %s", took)
		}
	})
}

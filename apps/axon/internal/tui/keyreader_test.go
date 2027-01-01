package tui

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func nextKey(t *testing.T, ch <-chan Key) Key {
	t.Helper()
	select {
	case k := <-ch:
		return k
	case <-time.After(5 * time.Second):
		t.Fatal("no key arrived")
	}
	return Key{}
}

// A paused reader leaves the input to another reader, such as an editor,
// and reads again after resumeReading.
func TestKeyReaderPause(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()
	fd := int(r.Fd())
	kr, err := newKeyReader(fd)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString("a")
	if k := nextKey(t, kr.ch); k.Rune != 'a' {
		t.Fatalf("got %+v, want a", k)
	}
	if held := kr.pause(); len(held) != 0 {
		t.Fatalf("held %+v, want none", held)
	}
	_, _ = w.WriteString("b")
	got := make(chan byte, 1)
	go func() {
		var b [1]byte
		if n, _ := unix.Read(fd, b[:]); n == 1 {
			got <- b[0]
		}
	}()
	select {
	case b := <-got:
		if b != 'b' {
			t.Fatalf("other reader got %q, want b", b)
		}
	case k := <-kr.ch:
		t.Fatalf("paused reader delivered %+v", k)
	case <-time.After(5 * time.Second):
		t.Fatal("the other reader got nothing")
	}
	kr.resumeReading()
	_, _ = w.WriteString("c")
	if k := nextKey(t, kr.ch); k.Rune != 'c' {
		t.Fatalf("got %+v, want c", k)
	}
}

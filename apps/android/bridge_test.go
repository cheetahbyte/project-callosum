package main

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/apps/ios/phone"
)

type memoryCredentials struct {
	mu   sync.Mutex
	data []byte
}

func (m *memoryCredentials) Get() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		return nil, nil
	}
	return append([]byte(nil), m.data...), nil
}

func (m *memoryCredentials) Set(secret []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = append([]byte(nil), secret...)
	return nil
}

func (m *memoryCredentials) Delete() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = nil
	return nil
}

type fakeScreen struct {
	mu     sync.Mutex
	onAct  func(string)
	states chan phone.State
}

func newFakeScreen() *fakeScreen {
	return &fakeScreen{states: make(chan phone.State, 16)}
}

func (f *fakeScreen) SetState(raw string) {
	var st phone.State
	if err := json.Unmarshal([]byte(raw), &st); err == nil {
		f.states <- st
	}
}

func (f *fakeScreen) OnAction(fn func(string)) {
	f.mu.Lock()
	f.onAct = fn
	f.mu.Unlock()
}

func (f *fakeScreen) CacheDir() string        { return "" }
func (f *fakeScreen) InstallAPK(string) error { return nil }

func (f *fakeScreen) emit(action string) {
	f.mu.Lock()
	fn := f.onAct
	f.mu.Unlock()
	if fn != nil {
		fn(action)
	}
}

func TestBridgeWaitsForShownAndEmitsUnpairedState(t *testing.T) {
	screen := newFakeScreen()
	wireBridge(screen, &memoryCredentials{}, "0.1.0", "http://127.0.0.1:1/unused")

	select {
	case st := <-screen.states:
		t.Fatalf("unexpected state before shown: %+v", st)
	case <-time.After(50 * time.Millisecond):
	}

	screen.emit(`{"do":"shown"}`)

	select {
	case st := <-screen.states:
		if st.Phase != phone.Unpaired {
			t.Fatalf("expected phase %q, got %q", phone.Unpaired, st.Phase)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial unpaired state")
	}

	screen.emit(`{"do":"pair","text":"not-a-valid-invite"}`)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case st := <-screen.states:
			if st.Problem != "" {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for pairing problem feedback")
		}
	}
}

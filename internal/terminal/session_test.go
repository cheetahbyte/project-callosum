package terminal

import (
	"strings"
	"testing"
	"time"
)

// TestToolOperationLeavesOneLine: a tool operation shows in the status
// while it runs and leaves one line with its outcome.
func TestToolOperationLeavesOneLine(t *testing.T) {
	tr := &fakeTransport{t: t, sends: make(chan *fakeTurn, 1)}
	var out, diag strings.Builder
	s := &Session{Transport: tr, In: strings.NewReader("read notes\n"), Out: &out, Err: &diag, Workspace: t.TempDir()}
	done := make(chan error, 1)
	go func() { done <- s.Run(t.Context()) }()
	var ft *fakeTurn
	select {
	case ft = <-tr.sends:
	case <-time.After(wait):
		t.Fatal("nothing was sent")
	}
	ft.emit(Event{Kind: EventProgress, Conversation: "c1", Run: "r1"})
	ft.emit(Event{Kind: EventProgress, Tool: "read"})
	ft.emit(Event{Kind: EventProgress, Tool: "read", Outcome: "ok"})
	ft.emit(Event{Kind: EventText, Text: "read it"})
	ft.end(completed, nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	d := diag.String()
	if strings.Count(d, "tool read") != 1 || !strings.Contains(d, "tool read ok\n") || strings.Count(d, "completed · ") != 1 || out.String() != "read it\n" {
		t.Fatalf("stdout %q, diagnostics:\n%s", out.String(), d)
	}
}

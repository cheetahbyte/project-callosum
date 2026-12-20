package terminal

import (
	"strings"
	"testing"
	"time"
)

// injected are sequences that a model, a tool or a saved record could
// send to take over the terminal: set the title, write the clipboard,
// clear the screen, move the cursor, recolor, ring the bell.
const injected = "\x1b]0;owned\x07\x1b]52;c;ZXZpbA==\x07\x1b[2J\x1b[5D\x1b[31m\u009b2J"

func TestTerminalShowsControlSequencesInWorkAsText(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("go")
	run.emit(Event{Kind: EventText, Text: "answer " + injected + " end\n"})
	run.emit(Event{Kind: EventNotice, Text: "callosum: provider said " + injected})
	run.emit(Event{Kind: EventProgress, Tool: "read" + injected})
	run.emit(Event{Kind: EventProgress, Tool: "read" + injected, Outcome: "error"})
	run.end(completed, nil)
	e.expect("answer ^[]0;owned^G^[]52;c;ZXZpbA==^G^[[2J^[[5D^[[31m^[[2J end\n")
	e.expect("callosum: provider said ^[]0;owned^G")
	e.expect("read^[]0;owned^G")
	e.expect("completed · ")
	out := e.screen.String()
	for _, seq := range []string{"\x1b]", "\x07", "\x1b[2J", "\x1b[5D", "\x1b[31m", "\u009b"} {
		if strings.Contains(out, seq) {
			t.Errorf("%q reached the terminal:\n%q", seq, out)
		}
	}
}

func TestPipedSessionKeepsAnswerTextAsSent(t *testing.T) {
	tr := &fakeTransport{t: t, sends: make(chan *fakeTurn, 1)}
	var out, diag strings.Builder
	s := &Session{Transport: tr, In: strings.NewReader("go\n"), Out: &out, Err: &diag, Workspace: t.TempDir()}
	done := make(chan error, 1)
	go func() { done <- s.Run(t.Context()) }()
	var ft *fakeTurn
	select {
	case ft = <-tr.sends:
	case <-time.After(wait):
		t.Fatal("nothing was sent")
	}
	ft.emit(Event{Kind: EventText, Text: "raw \x1b[1mbold\x1b[0m\r\n"})
	ft.end(completed, nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if out.String() != "raw \x1b[1mbold\x1b[0m\r\n" {
		t.Fatalf("piped answer changed: %q", out.String())
	}
}

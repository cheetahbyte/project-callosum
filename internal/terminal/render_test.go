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

// TestStatusKeepsWholeHintsInTheWidth: at 80 columns the working status
// shows the state and every key hint whole; a narrower terminal leaves
// out hints rather than cutting one off.
func TestStatusKeepsWholeHintsInTheWidth(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("go") // up to "working 0s · request 1"
	e.expect(" · Ctrl-C interrupts · Enter asks · /steer changes it\n")
	run.end(completed, nil)
	e.expect("completed · ")

	narrow := startEditor(t, func(s *Session) { s.Width = func() int { return 50 } })
	run = narrow.working("go")
	narrow.expect(" · Ctrl-C interrupts\n")
	run.end(completed, nil)
	narrow.expect("completed · ")
}

// TestLineStatusFitsTheTerminal: without the editor, the transient status
// is one row that fits the width, so erasing that row erases all of it.
func TestLineStatusFitsTheTerminal(t *testing.T) {
	tr := &fakeTransport{t: t, sends: make(chan *fakeTurn, 1)}
	var diag display
	diag.changed = make(chan struct{}, 1)
	var out strings.Builder
	s := &Session{Transport: tr, In: strings.NewReader("go\n"), Out: &out, Err: &diag, Workspace: t.TempDir(),
		Styled: true, Width: func() int { return 24 }}
	done := make(chan error, 1)
	go func() { done <- s.Run(t.Context()) }()
	ft := <-tr.sends
	ft.emit(Event{Kind: EventProgress, Tool: "a_tool_with_a_long_name"})
	ft.emit(Event{Kind: EventProgress, Tool: "a_tool_with_a_long_name", Outcome: "ok"})
	ft.end(completed, nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// A status is written after an erase and ends with the next erase;
	// permanent lines end with a newline.
	var shown int
	for _, row := range strings.Split(diag.String(), eraseLine)[1:] {
		if strings.Contains(row, "\n") {
			continue
		}
		shown++
		if cells(row) > 23 {
			t.Fatalf("status row %q is wider than 23 cells:\n%q", row, diag.String())
		}
	}
	if shown == 0 {
		t.Fatalf("no status shown:\n%q", diag.String())
	}
}

// TestDimmingLeavesWhatNeedsAttention: with color, finished tools and a
// completed run are dimmed; a failed tool and a failed run are not, and a
// tool line is marked apart from answer text.
func TestDimmingLeavesWhatNeedsAttention(t *testing.T) {
	e := startEditor(t, func(s *Session) { s.Color = true })
	run := e.working("go")
	run.emit(Event{Kind: EventProgress, Tool: "read"})
	run.emit(Event{Kind: EventProgress, Tool: "read", Outcome: "ok"})
	e.expect(dimOn + "· tool read ok" + dimOff + "\n")
	run.emit(Event{Kind: EventProgress, Tool: "edit"})
	run.emit(Event{Kind: EventProgress, Tool: "edit", Outcome: "error"})
	e.expect("\x1b[J· tool edit error\n")
	run.end(completed, nil)
	e.expect(dimOn + "completed · 1s")

	run = e.working("again")
	run.end(Result{Conversation: "c1", Run: "r2", Outcome: "failed", Elapsed: "1s", Tokens: "unknown"}, nil)
	e.expect("\x1b[Jfailed · 1s · tokens unknown · run r2\n")
}

// TestShellLineSaysHowTheCommandEnded: a failing check and its passing
// retest leave different lines; only a command that exited 0 is dimmed.
func TestShellLineSaysHowTheCommandEnded(t *testing.T) {
	code := func(n int) *int { return &n }
	e := startEditor(t, func(s *Session) { s.Color = true })
	run := e.working("check")
	for _, c := range []struct {
		event Event
		line  string
	}{
		{Event{Outcome: "ok", ShellStatus: "exited", ExitCode: code(1)}, "\x1b[J· tool shell exit 1\n"},
		{Event{Outcome: "ok", ShellStatus: "exited", ExitCode: code(0)}, dimOn + "· tool shell exit 0" + dimOff + "\n"},
		{Event{Outcome: "error", ShellStatus: "timeout"}, "\x1b[J· tool shell timeout\n"},
		{Event{Outcome: "error", ShellStatus: "launch_failed"}, "\x1b[J· tool shell launch failed\n"},
		{Event{Outcome: "cancelled", ShellStatus: "cancelled"}, "\x1b[J· tool shell cancelled\n"},
		{Event{Outcome: "rejected"}, "\x1b[J· tool shell rejected\n"},
	} {
		run.emit(Event{Kind: EventProgress, Tool: "shell"})
		ev := c.event
		ev.Kind, ev.Tool = EventProgress, "shell"
		run.emit(ev)
		e.expect(c.line)
	}
	run.end(completed, nil)
	e.expect("completed · ")
}

package terminal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestToolOperationLeavesOneLine: a tool operation shows in the status
// while it runs and leaves one line with its outcome. Turns carry no tool
// flag (see turnArgs), so the command's tool events come from the
// transport here.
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

func TestScriptedSessionInput(t *testing.T) {
	p := newProvider(t, func(n int, s *stream) { s.answer([]string{"one", "two", "three"}[n]) })
	p.setenv(t)
	script := "first \\\nline two\n\n   \n/bogus\nfollow-up\n/new\nfresh"
	var out, diag strings.Builder
	s := &Session{Transport: &CLI{Path: callosumBin}, In: strings.NewReader(script), Out: &out, Err: &diag}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(p.requests()); n != 3 {
		t.Fatalf("%d requests; diagnostics:\n%s", n, diag.String())
	}
	if got := p.texts(0); !slices.Equal(got, []string{"first \nline two"}) {
		t.Errorf("continued prompt sent as %q", got)
	}
	if got := p.texts(1); !slices.Equal(got, []string{"first \nline two", "one", "follow-up"}) {
		t.Errorf("follow-up sent as %q", got)
	}
	if got := p.texts(2); !slices.Equal(got, []string{"fresh"}) {
		t.Errorf("/new did not start a new conversation: %q", got)
	}
	if out.String() != "one\ntwo\nthree\n" {
		t.Errorf("answers %q", out.String())
	}
	d := diag.String()
	if !strings.HasPrefix(d, "callosum · "+cwd(t)+" · /help lists commands\n") || !strings.Contains(d, "unknown command /bogus") || strings.Count(d, "completed · ") != 3 || strings.ContainsRune(d+out.String(), 0x1b) {
		t.Errorf("diagnostics:\n%s", d)
	}
}

func TestFailedCommandIsReportedAsCallosum(t *testing.T) {
	p := newProvider(t, func(_ int, s *stream) { s.answer("unused") })
	p.setenv(t)
	var out, diag strings.Builder
	s := &Session{Transport: &CLI{Path: callosumBin}, In: strings.NewReader("/resume no-such-conversation\n"), Out: &out, Err: &diag}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := diag.String(); !strings.Contains(d, "\ncallosum: callosum resume exited with status 1\n") || len(p.requests()) != 0 {
		t.Fatalf("stdout %q, diagnostics:\n%s", out.String(), d)
	}
}

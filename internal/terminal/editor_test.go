package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTurn is one Send call to a fakeTransport, which the test drives.
type fakeTurn struct {
	t        *testing.T
	turn     Turn
	ctx      context.Context
	events   chan Event
	result   chan sent
	returned chan struct{}
}

// emit makes the turn report e.
func (f *fakeTurn) emit(e Event) {
	f.t.Helper()
	select {
	case f.events <- e:
	case <-time.After(wait):
		f.t.Fatalf("event %+v was not observed", e)
	}
}

// end makes Send return r.
func (f *fakeTurn) end(r Result, err error) {
	f.t.Helper()
	select {
	case f.result <- sent{r, err}:
	case <-time.After(wait):
		f.t.Fatal("Send did not return")
	}
}

// cancelled waits until the turn is cancelled.
func (f *fakeTurn) cancelled() {
	f.t.Helper()
	select {
	case <-f.ctx.Done():
	case <-time.After(wait):
		f.t.Fatal("the turn was not cancelled")
	}
}

// steered is one Steer call to a fakeTransport.
type steered struct {
	dir, run, message string
}

// fakeTransport hands each Send to the test and records inspections and
// steering.
type fakeTransport struct {
	t       *testing.T
	sends   chan *fakeTurn
	steer   func(diag io.Writer) error // the outcome of Steer; nil records it
	mu      sync.Mutex
	inspded []Inspection
	inDirs  []string // the workspace of each inspection
	steers  []steered
	turns   []*fakeTurn
}

// endAll ends every turn still in Send as cancelled.
func (f *fakeTransport) endAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ft := range f.turns {
		go func() {
			select {
			case ft.result <- sent{Result{Outcome: "cancelled"}, nil}:
			case <-ft.returned:
			}
		}()
	}
}

func (f *fakeTransport) Send(ctx context.Context, turn Turn, observe func(Event)) (Result, error) {
	ft := &fakeTurn{t: f.t, turn: turn, ctx: ctx, events: make(chan Event), result: make(chan sent), returned: make(chan struct{})}
	defer close(ft.returned)
	f.mu.Lock()
	f.turns = append(f.turns, ft)
	f.mu.Unlock()
	f.sends <- ft
	for {
		select {
		case e := <-ft.events:
			observe(e)
		case r := <-ft.result:
			return r.res, r.err
		}
	}
}

func (f *fakeTransport) Inspect(_ context.Context, dir string, what Inspection, _, _ io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inspded = append(f.inspded, what)
	f.inDirs = append(f.inDirs, dir)
	return nil
}

func (f *fakeTransport) Steer(_ context.Context, dir, run, message string, diag io.Writer) error {
	f.mu.Lock()
	f.steers = append(f.steers, steered{dir, run, message})
	f.mu.Unlock()
	if f.steer == nil {
		return nil
	}
	return f.steer(diag)
}

func (f *fakeTransport) inspected() []Inspection {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.inspded)
}

func (f *fakeTransport) steered() []steered {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.steers)
}

// display collects what the session writes, as one terminal would.
type display struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	changed chan struct{}
}

func (d *display) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.buf.Write(p)
	select {
	case d.changed <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (d *display) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.buf.String()
}

// editorSession is a session in editor mode whose keys come from a pipe.
type editorSession struct {
	t          *testing.T
	tr         *fakeTransport
	dir        string // the starting workspace
	keys       *io.PipeWriter
	screen     *display
	interrupts chan struct{}
	done       chan error
	pos        int
}

func startEditor(t *testing.T, configure func(*Session)) *editorSession {
	t.Helper()
	in, keys := io.Pipe()
	e := &editorSession{
		t: t, tr: &fakeTransport{t: t, sends: make(chan *fakeTurn, 8)}, keys: keys, dir: t.TempDir(),
		screen: &display{changed: make(chan struct{}, 1)}, interrupts: make(chan struct{}, 1), done: make(chan error, 1),
	}
	s := &Session{
		Transport: e.tr, In: in, Out: e.screen, Err: e.screen, Interrupts: e.interrupts,
		Workspace: e.dir, Editor: true, OutTerminal: true, Styled: true,
	}
	if configure != nil {
		configure(s)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { e.done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		_ = keys.Close()
		e.tr.endAll()
		select {
		case err := <-e.done:
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrForcedExit) {
				t.Error(err)
			}
		case <-time.After(wait):
			t.Error("the session did not end")
		}
	})
	e.expect(" > ")
	return e
}

// press writes keys as one read of the terminal.
func (e *editorSession) press(keys string) {
	e.t.Helper()
	if _, err := e.keys.Write([]byte(keys)); err != nil {
		e.t.Fatal(err)
	}
}

// expect waits for want to appear after the previous match.
func (e *editorSession) expect(want string) {
	e.t.Helper()
	deadline := time.After(wait)
	for {
		out := e.screen.String()
		if i := strings.Index(out[e.pos:], want); i >= 0 {
			e.pos += i + len(want)
			return
		}
		select {
		case <-e.screen.changed:
		case <-deadline:
			e.t.Fatalf("no %q after position %d in output:\n%q", want, e.pos, out)
		}
	}
}

// sent waits for the next Send.
func (e *editorSession) sent() *fakeTurn {
	e.t.Helper()
	select {
	case ft := <-e.tr.sends:
		return ft
	case <-time.After(wait):
		e.t.Fatalf("nothing was sent; output:\n%q", e.screen.String())
		return nil
	}
}

// nothingSent fails if a Send is waiting.
func (e *editorSession) nothingSent() {
	e.t.Helper()
	select {
	case ft := <-e.tr.sends:
		e.t.Fatalf("sent %+v", ft.turn)
	default:
	}
}

// exit presses Ctrl-D and waits for the session to end.
func (e *editorSession) exit() {
	e.t.Helper()
	e.press("\x04")
	select {
	case err := <-e.done:
		e.done <- err
		if err != nil {
			e.t.Fatal(err)
		}
	case <-time.After(wait):
		e.t.Fatalf("the session did not exit; output:\n%q", e.screen.String())
	}
}

// working starts a run with prompt and reports conversation c1 and run r1.
func (e *editorSession) working(prompt string) *fakeTurn {
	e.t.Helper()
	e.press(prompt + "\r")
	ft := e.sent()
	ft.emit(Event{Kind: EventProgress, Conversation: "c1", Run: "r1"})
	ft.emit(Event{Kind: EventProgress, Request: 1})
	e.expect("working 0s · request 1")
	return ft
}

const busyRow = "question about the work (does not change it) > "

var completed = Result{Conversation: "c1", Run: "r1", Outcome: "completed", Elapsed: "1s", Tokens: "unknown"}

func TestQuestionDuringRunIsAnsweredSeparately(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("first")
	if run.turn != (Turn{Prompt: "first", Workspace: e.dir}) {
		t.Fatalf("prompt sent as %+v", run.turn)
	}
	e.expect(busyRow)
	e.press("how is it?\r")
	e.expect(">> question about the work: how is it?")
	q := e.sent()
	if q.turn != (Turn{Prompt: "how is it?", Conversation: "c1", FollowUpRun: "r1", Workspace: e.dir}) {
		t.Fatalf("question sent as %+v", q.turn)
	}
	e.expect("1 question pending")
	q.emit(Event{Kind: EventProgress, Conversation: "side", Run: "r2"})
	q.emit(Event{Kind: EventNotice, Text: "callosum: conversation c1 is working in run r1"})
	q.emit(Event{Kind: EventText, Text: "it is "})
	run.emit(Event{Kind: EventText, Text: "still working\n"})
	e.expect("still working\n")
	q.emit(Event{Kind: EventText, Text: "fine"})
	q.end(Result{Conversation: "side", Run: "r2", Outcome: "completed", Elapsed: "2s", Tokens: "unknown"}, nil)
	e.expect(`answer to the question "how is it?" (the working run was not changed):`)
	e.expect("callosum: conversation c1 is working in run r1\n")
	e.expect("it is fine\n")
	e.expect("question completed · 2s · tokens unknown · run r2 · the working run was not changed\n")
	if strings.Contains(e.screen.String(), "it is \x1b") || strings.Count(e.screen.String(), "it is ") != 1 {
		t.Fatalf("the answer was interleaved with the run:\n%q", e.screen.String())
	}
	run.end(completed, nil)
	e.expect("completed · 1s · tokens unknown · run r1\n")
	e.expect("c1 > ")
	e.press("next\r")
	if next := e.sent(); next.turn.Conversation != "c1" {
		t.Fatalf("the question's conversation replaced the session's: %+v", next.turn)
	}
}

func TestSteerReachesWorkingRun(t *testing.T) {
	e := startEditor(t, func(s *Session) {
		tr, ok := s.Transport.(*fakeTransport)
		if !ok {
			t.Fatalf("transport is %T, want *fakeTransport", s.Transport)
		}
		tr.steer = func(diag io.Writer) error {
			_, _ = io.WriteString(diag, "steering=s1 run=r1 conversation=c1 state=pending in_flight=request\n")
			return nil
		}
	})
	run := e.working("first")
	e.press("/steer be brief\r")
	e.expect(">> steering: be brief\n")
	e.expect("steering=s1 run=r1 ")
	if got := e.tr.steered(); !slices.Equal(got, []steered{{e.dir, "r1", "be brief"}}) {
		t.Fatalf("steering %+v", got)
	}
	e.nothingSent()
	run.end(completed, nil)
}

func TestUnsentMessagesComeBack(t *testing.T) {
	refused := func(s *Session) {
		tr, ok := s.Transport.(*fakeTransport)
		if !ok {
			t.Fatalf("transport is %T, want *fakeTransport", s.Transport)
		}
		tr.steer = func(io.Writer) error {
			return errors.New("cannot steer run r1: too long; nothing was recorded")
		}
	}
	for _, c := range []struct {
		name      string
		configure func(*Session)
		setup     func(e *editorSession) // leaves the session where text is refused
		text, why string
		row       string // the input row with the text given back
	}{
		{"question before the run reported", nil, func(e *editorSession) {
			e.press("first\r")
			e.sent()
			e.expect(busyRow)
		}, "early?", "has not reported its conversation yet", busyRow},
		{"too many questions", nil, func(e *editorSession) {
			e.working("first")
			for i := range maxQuestions {
				e.press("q" + string(rune('0'+i)) + "\r")
				e.sent()
			}
			e.expect("4 questions pending")
		}, "one more", "4 questions are already being answered", busyRow},
		{"steer without a run", nil, func(*editorSession) {}, "/steer go", "no run is working", "new > "},
		{"steering refused", refused, func(e *editorSession) {
			e.working("first")
		}, "/steer go", "the steering was not recorded", busyRow},
		{"prompt while questions remain", nil, func(e *editorSession) {
			run := e.working("first")
			e.press("q\r")
			e.sent()
			run.end(completed, nil)
			e.expect("c1 > ")
		}, "next prompt", "questions about the last run are still being answered", "c1 > "},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := startEditor(t, c.configure)
			c.setup(e)
			e.press(c.text + "\r")
			e.expect(c.why)
			e.expect("; nothing was sent\n")
			e.expect(c.row + c.text)
			e.nothingSent()
		})
	}
}

func TestLateQuestionReturnsToDraft(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("first")
	e.press("late question\r")
	q := e.sent()
	run.end(completed, nil)
	e.expect("c1 > ")
	q.end(Result{}, ErrUnsendable)
	e.expect("the question could not be sent; nothing was sent\n")
	e.expect("c1 > late question")
	e.nothingSent()
}

func TestUnsendablePromptIsRecalledWhenTheEditorHasADraft(t *testing.T) {
	e := startEditor(t, nil)
	e.press("resume\r")
	ft := e.sent()
	e.press("draft")
	e.expect(busyRow + "draft")
	ft.end(Result{}, ErrUnsendable)
	e.expect("the prompt could not be sent; nothing was sent\n")
	e.expect("new > draft")
	e.press("\x1b[A")
	e.expect("new > resume")
	e.press("\x1b[B")
	e.expect("new > draft")
}

func TestCommandsThatLeaveWaitWhileBusy(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("first")
	for _, cmd := range []string{"/new", "/quit", "/resume c0"} {
		e.press(cmd + "\r")
		e.expect(">> command: " + cmd + "\n")
		e.expect(strings.Fields(cmd)[0] + " waits until nothing is in flight: interrupt the run first (Ctrl-C); nothing was sent\n")
		e.expect(busyRow + cmd)
		e.press("\x15") // Ctrl-U
		e.expect(busyRow + "\r")
	}
	e.press("/help\r")
	e.expect("/steer MESSAGE")
	e.expect("Enter sends the line as a question about the work")
	e.press("/history r0\r")
	e.expect(">> command: /history r0")
	e.press("\x04")
	e.expect("Ctrl-D exits only when nothing is in flight: interrupt the run first (Ctrl-C)\n")
	select {
	case err := <-e.done:
		t.Fatalf("the session ended while busy: %v", err)
	default:
	}
	if got := e.tr.inspected(); !slices.Equal(got, []Inspection{{Run: "r0"}}) {
		t.Fatalf("inspections %+v", got)
	}
	run.end(completed, nil)
	e.expect("c1 > ")
	e.exit()
}

func TestCtrlCWhileBusyKeepsDraft(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("first")
	e.press("q\r")
	q := e.sent()
	e.press("my draft")
	e.expect(busyRow + "my draft")
	e.interrupts <- struct{}{}
	e.expect("interrupting the run\n")
	run.cancelled()
	q.cancelled()
	e.expect("stopping ")
	e.press("\r")
	e.expect("cancellation is still pending; nothing was sent")
	e.expect(busyRow + "my draft")
	e.nothingSent()
	e.press("\x03") // the byte, when the terminal does not raise SIGINT
	e.expect(stillStopping + "\n")
	run.end(Result{Conversation: "c1", Run: "r1", Outcome: "cancelled", Elapsed: "1s", Tokens: "unknown"}, nil)
	q.end(Result{Outcome: "cancelled", Run: "r2", Elapsed: "1s", Tokens: "unknown"}, nil)
	e.expect("question cancelled · ")
	e.expect("c1 > my draft")
	e.nothingSent()
}

func TestCtrlCAtIdleRemembersDraft(t *testing.T) {
	e := startEditor(t, nil)
	e.press("half a thought")
	e.expect("new > half a thought")
	e.interrupts <- struct{}{}
	e.expect("(draft cleared; Up brings it back; Ctrl-D or /quit exits)\n")
	e.expect("new > \r")
	e.press("\x03")
	e.expect("(Ctrl-D or /quit exits)\n")
	e.press("\x1b[A")
	e.expect("new > half a thought")
	e.nothingSent()
	select {
	case err := <-e.done:
		t.Fatalf("Ctrl-C ended the session: %v", err)
	default:
	}
}

func TestUpRecallsEarlierPrompt(t *testing.T) {
	e := startEditor(t, nil)
	e.working("first prompt").end(completed, nil)
	e.expect("c1 > ")
	e.press("\x1b[A")
	e.expect("c1 > first prompt")
	e.press("\r")
	if again := e.sent(); again.turn != (Turn{Prompt: "first prompt", Conversation: "c1", Workspace: e.dir}) {
		t.Fatalf("recalled prompt sent as %+v", again.turn)
	}
}

func TestInputBeyondLimitIsReported(t *testing.T) {
	e := startEditor(t, nil)
	e.press(strings.Repeat("a", 256<<10+1))
	e.expect("input beyond 256 KiB was not accepted\n")
	e.nothingSent()
}

func TestAnswerWrapsAtWordsInTheLiveRegion(t *testing.T) {
	e := startEditor(t, func(s *Session) { s.Width = func() int { return 20 } })
	e.press("first\r")
	run := e.sent()
	run.emit(Event{Kind: EventProgress, Conversation: "c1", Run: "r1"})
	run.emit(Event{Kind: EventText, Text: "hello world this is long"})
	e.expect("hello world this\n")
	// The open row, then the status and the input row, each in 19 cells:
	// no key hint fits whole, so none is shown cut off.
	e.expect("is long\nworking 0s\nquestion a > \r")
	run.emit(Event{Kind: EventText, Text: " and done"})
	run.end(completed, nil)
	e.expect("is long and done\n")
}

func TestAnswerToAnotherDeviceSkipsTheLiveRegion(t *testing.T) {
	var out display
	out.changed = make(chan struct{}, 1)
	e := startEditor(t, func(s *Session) { s.Out, s.OutTerminal = &out, false })
	run := e.working("first")
	run.emit(Event{Kind: EventText, Text: "partial"})
	run.emit(Event{Kind: EventNotice, Text: "a notice"})
	e.expect("a notice\n")
	run.emit(Event{Kind: EventText, Text: " answer"})
	run.end(completed, nil)
	e.expect("completed · ")
	if out.String() != "partial answer\n" {
		t.Fatalf("stdout %q", out.String())
	}
	if strings.Contains(e.screen.String(), "partial") {
		t.Fatalf("answer text on the terminal:\n%q", e.screen.String())
	}
}

func TestUnresponsiveRunCanBeAbandonedAfterInterrupt(t *testing.T) {
	e := startEditor(t, nil)
	run := e.working("first")
	e.press("draft")
	e.expect(busyRow + "draft")
	e.press("\x03")
	e.expect("interrupting the run\n")
	run.cancelled()
	e.expect("Ctrl-C again to exit")
	e.press("\x03")
	select {
	case err := <-e.done:
		e.done <- err
		if !errors.Is(err, ErrForcedExit) {
			t.Fatalf("exit error = %v", err)
		}
	case <-time.After(wait):
		t.Fatal("terminal waited for the unresponsive run")
	}
}

func TestSlashCompletionDoesNotSendDraft(t *testing.T) {
	e := startEditor(t, nil)
	e.press("/pw")
	e.expect("> /pwd")
	e.press("\t")
	e.expect(" > /pwd")
	e.nothingSent()
	e.press("\r")
	e.expect(">> command: /pwd")
	e.expect("workspace ")
}

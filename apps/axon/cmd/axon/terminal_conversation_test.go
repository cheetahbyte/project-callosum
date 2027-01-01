package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

const conversationWait = 5 * time.Second

// memoryCall is one request the terminal made of its backend.
type memoryCall struct {
	method, id, text string
	reply            core.Reply
}

// memorySession is a backend without a transport or a runtime. It records
// what the terminal asks for; the test decides what happens next. Besides the
// required session it offers only questions and the queue.
type memorySession struct {
	state   terminalapi.StateResult
	history memoryHistory
	notes   chan terminalapi.Notification
	calls   chan memoryCall
	done    chan struct{}
}

var (
	_ terminalSession  = (*memorySession)(nil)
	_ questionControls = (*memorySession)(nil)
	_ queueControls    = (*memorySession)(nil)
)

func newMemorySession(messages ...*core.Message) *memorySession {
	s := &memorySession{
		notes: make(chan terminalapi.Notification, 64),
		calls: make(chan memoryCall, 64),
		done:  make(chan struct{}),
	}
	for i, m := range messages {
		s.history.records = append(s.history.records, terminalapi.HistoryRecord{
			Pos: int64(i + 1), Boundary: m.Role != core.RoleTool, Message: m,
		})
	}
	s.history.end = int64(len(messages) + 1)
	return s
}

func (s *memorySession) Notifications() <-chan terminalapi.Notification { return s.notes }
func (s *memorySession) Done() <-chan struct{}                          { return s.done }
func (s *memorySession) Err() error                                     { return nil }
func (s *memorySession) History(context.Context) historySource          { return s.history }

func (s *memorySession) State(context.Context) (terminalapi.StateResult, error) {
	return s.state, nil
}

func (s *memorySession) Close() error {
	s.calls <- memoryCall{method: "close"}
	return nil
}

func (s *memorySession) Leave() {
	s.calls <- memoryCall{method: "leave"}
	close(s.done)
}

func (s *memorySession) Prompt(_ context.Context, text string, _ []core.Image) error {
	s.calls <- memoryCall{method: "prompt", text: text}
	return nil
}

func (s *memorySession) QueueInput(_ context.Context, op string, q core.QueuedMessage, done func(int64, error)) error {
	s.notes <- terminalapi.Notification{ApplyReply: func() { done(7, nil) }}
	s.calls <- memoryCall{method: "queue", id: op, text: q.Text}
	return nil
}

func (s *memorySession) TakeQueuedInOrder(_ context.Context, op string, _ func([]int64, []string, error)) error {
	s.calls <- memoryCall{method: "take queued", id: op}
	return nil
}

func (s *memorySession) Abort(_ context.Context, op string) error {
	s.calls <- memoryCall{method: "abort", id: op}
	return nil
}

func (s *memorySession) Answer(_ context.Context, id string, r core.Reply) error {
	s.calls <- memoryCall{method: "answer", id: id, reply: r}
	return nil
}

func (s *memorySession) Dismiss(_ context.Context, id string) error {
	s.calls <- memoryCall{method: "dismiss", id: id}
	return nil
}

func (s *memorySession) Back(_ context.Context, id string, draft core.Reply) error {
	s.calls <- memoryCall{method: "back", id: id, reply: draft}
	return nil
}

// memoryHistory pages from one boundary to the next, the smallest page a
// backend may return. end is a position after the last record.
type memoryHistory struct {
	records []terminalapi.HistoryRecord
	end     int64
}

func (h memoryHistory) Start() int64 {
	if len(h.records) == 0 {
		return h.end
	}
	return h.records[0].Pos
}

func (h memoryHistory) End() int64 { return h.end }

// index is the first record at or after pos.
func (h memoryHistory) index(pos int64) int {
	i := slices.IndexFunc(h.records, func(r terminalapi.HistoryRecord) bool { return r.Pos >= pos })
	if i < 0 {
		return len(h.records)
	}
	return i
}

func (h memoryHistory) Before(end int64, _ int) ([]terminalapi.HistoryRecord, int64, error) {
	to := h.index(end)
	if to == 0 {
		return nil, end, nil
	}
	from := to - 1
	for from > 0 && !h.records[from].Boundary {
		from--
	}
	return slices.Clone(h.records[from:to]), h.records[from].Pos, nil
}

func (h memoryHistory) From(start, limit int64, _ int) ([]terminalapi.HistoryRecord, int64, error) {
	from, stop := h.index(start), h.index(limit)
	if from >= stop {
		return nil, min(limit, h.end), nil
	}
	to := from + 1
	for to < stop && !h.records[to].Boundary {
		to++
	}
	next := min(limit, h.end)
	if to < stop {
		next = h.records[to].Pos
	}
	return slices.Clone(h.records[from:to]), next, nil
}

// conversation is a user at the terminal: it types keys into the real
// session loop and reads what the loop shows.
type conversation struct {
	t    *testing.T
	s    *memorySession
	ui   *attachUI
	keys chan tui.Key
	exit chan int
}

func startConversation(t *testing.T, s *memorySession, state terminalapi.StateResult) *conversation {
	t.Helper()
	state.RuntimeUpdates = true
	s.state = state
	target := sessionTarget{dir: t.TempDir()}
	if len(s.history.records) > 0 {
		target.resume = state.SessionID
	}
	return converse(t, s, s, target, state)
}

// converse runs the terminal on client, whose notifications go through
// s.notes.
func converse(t *testing.T, s *memorySession, client terminalSession, target sessionTarget, state terminalapi.StateResult) *conversation {
	t.Helper()
	return converseOn(t, &tui.Terminal{}, s, client, target, state)
}

func converseOn(t *testing.T, term *tui.Terminal, s *memorySession, client terminalSession, target sessionTarget, state terminalapi.StateResult) *conversation {
	t.Helper()
	// Keep the terminal from changing the scheduler of the test process.
	t.Setenv("GOMAXPROCS", "4")
	off := false
	st := config.Settings{Header: &off, Images: &off, Theme: "dark", StatusLine: []string{"context"}}
	c := &conversation{t: t, s: s, keys: make(chan tui.Key), exit: make(chan int, 1)}
	sigs := make(chan os.Signal)
	open := func(context.Context, sessionTarget) openedSession {
		return openedSession{client: client, hello: terminalapi.HelloResult{State: state}}
	}
	ui, err := openTerminalSession(term, c.keys, sigs, target, st, open)
	if err != nil {
		t.Fatal(err)
	}
	ui.width = 80
	ui.md.SetWidth(ui.mdWidth())
	c.ui = ui
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		c.exit <- ui.runSession(c.keys, sigs)
	}()
	t.Cleanup(func() {
		close(c.keys)
		select {
		case <-stopped:
		case <-time.After(conversationWait):
			t.Error("the terminal did not stop")
		}
	})
	return c
}

func (c *conversation) press(k tui.Key) {
	c.t.Helper()
	select {
	case c.keys <- k:
	case <-time.After(conversationWait):
		c.t.Fatalf("the terminal did not take key %+v", k)
	}
}

func (c *conversation) typeText(text string) {
	c.t.Helper()
	for _, r := range text {
		c.press(tui.Key{Rune: r})
	}
}

func (c *conversation) say(text string) {
	c.t.Helper()
	c.typeText(text)
	c.press(tui.Key{Name: "enter"})
}

func (c *conversation) quit() {
	c.t.Helper()
	c.press(tui.Key{Name: "ctrl+d"})
	select {
	case code := <-c.exit:
		if code != 0 {
			c.t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(conversationWait):
		c.t.Fatal("Ctrl+D did not end the session")
	}
	c.expectCall(memoryCall{method: "leave"})
}

func (c *conversation) expectCall(want memoryCall) {
	c.t.Helper()
	select {
	case got := <-c.s.calls:
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
			c.t.Fatalf("backend got %+v, want %+v", got, want)
		}
	case <-time.After(conversationWait):
		c.t.Fatalf("backend got no request, want %+v", want)
	}
}

func (c *conversation) emit(e core.Event) {
	c.s.notes <- terminalapi.Notification{Type: "event", Source: "root", Event: &e}
}

func (c *conversation) stream(text string) {
	c.emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: text}})
}

func (c *conversation) start(op string) {
	c.s.notes <- terminalapi.Notification{Type: "operation_started",
		OpStarted: &terminalapi.OperationStarted{OperationID: op, Kind: "prompt"}}
}

func (c *conversation) finish(op, outcome string, undelivered ...int64) {
	c.s.notes <- terminalapi.Notification{Type: "operation_finished",
		OpFinished: &terminalapi.OperationFinished{OperationID: op, Outcome: outcome, UndeliveredRequestIDs: undelivered}}
}

func (c *conversation) closeQuestion(op, id, reason string) {
	c.s.notes <- terminalapi.Notification{Type: "question_closed",
		QuestionClosed: &terminalapi.QuestionClosed{OperationID: op, QuestionID: id, Reason: reason}}
}

// shownView is what the terminal shows once it has handled every notification
// sent before: the transcript, the input box, the open question, and the
// reported program status. It is read on the loop's own goroutine.
type shownView struct{ transcript, box, question, status string }

func (c *conversation) view() shownView {
	c.t.Helper()
	seen := make(chan shownView, 1)
	c.s.notes <- terminalapi.Notification{ApplyReply: func() {
		c.ui.drawAll()
		rows, _ := c.ui.screen.Transcript().View(80, 200)
		v := shownView{transcript: plainText(rows), status: c.ui.programStatus().State}
		if c.ui.choice != nil {
			box, _, _ := c.ui.choice.PromptBox(80, 1)
			v.box = plainText(box)
			v.question = c.ui.choice.Question() + "\n" + plainText(c.ui.choice.RenderMenu(80, 20))
		} else {
			box, _, _ := c.ui.editor.RenderBox(80, 1)
			v.box = plainText(box)
		}
		seen <- v
	}}
	select {
	case v := <-seen:
		return v
	case <-time.After(conversationWait):
		c.t.Fatal("the terminal stopped handling notifications")
		return shownView{}
	}
}

// await polls for state that a worker goroutine brings to the loop.
func (c *conversation) await(what string, ok func(shownView) bool) shownView {
	c.t.Helper()
	deadline := time.Now().Add(conversationWait)
	for {
		v := c.view()
		if ok(v) {
			return v
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("never saw %s; last view:\n%+v", what, v)
		}
		time.Sleep(time.Millisecond)
	}
}

func plainText(rows []string) string { return strings.Join(plain(rows), "\n") }

// expectInOrder checks that every text is shown exactly once, in this order.
func expectInOrder(t *testing.T, shown string, texts ...string) {
	t.Helper()
	at := 0
	for _, text := range texts {
		if n := strings.Count(shown, text); n != 1 {
			t.Fatalf("%q is shown %d times, want once:\n%s", text, n, shown)
		}
		i := strings.Index(shown, text)
		if i < at {
			t.Fatalf("%q is shown out of order:\n%s", text, shown)
		}
		at = i
	}
}

func TestTerminalConversationStreamsToolsAndAnswersQuestions(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	c := startConversation(t, newMemorySession(), terminalapi.StateResult{SessionID: "memory"})

	c.say("Fix the parser")
	c.expectCall(memoryCall{method: "prompt", text: "Fix the parser"})
	c.start("op1")
	c.stream("Reading the ")
	c.stream("grammar")
	v := c.view()
	expectInOrder(t, v.transcript, "Fix the parser", "Reading the grammar")
	if v.status != "working" {
		t.Fatalf("status while streaming = %q, want working", v.status)
	}

	args := `{"path":"parser.go"}`
	c.emit(toolEvent(core.EvToolStart, "call1", "read", args, "", false))
	expectInOrder(t, c.view().transcript, "Reading the grammar", "Read(parser.go)")
	c.emit(toolEvent(core.EvToolEnd, "call1", "read", args, "", false))
	v = c.view()
	expectInOrder(t, v.transcript, "Reading the grammar", "1 read")
	if strings.Contains(v.transcript, "Read(parser.go)") {
		t.Fatalf("a finished call is still shown as running:\n%s", v.transcript)
	}

	c.s.notes <- terminalapi.Notification{Type: "question", Question: &terminalapi.QuestionEvent{
		OperationID: "op1", QuestionID: "q1", Question: "Which grammar?",
		Choices: []core.Choice{{Label: "Strict"}, {Label: "Lenient"}},
	}}
	v = c.view()
	expectInOrder(t, v.question, "Which grammar?", "Strict", "Lenient")
	if v.status != "blocked" {
		t.Fatalf("status with an open question = %q, want blocked", v.status)
	}
	c.press(tui.Key{Name: "down"})
	c.press(tui.Key{Name: "enter"})
	c.expectCall(memoryCall{method: "answer", id: "q1", reply: core.Reply{Selected: []int{1}}})
	c.closeQuestion("op1", "q1", "answered")
	if v = c.view(); v.question != "" || v.status != "working" {
		t.Fatalf("after the answer: question %q, status %q; want none, working", v.question, v.status)
	}

	c.stream("The parser is lenient now.")
	c.emit(core.Event{Kind: core.EvAssistant, Message: &core.Message{Role: core.RoleAssistant, StopReason: core.StopEnd,
		Blocks: []core.Block{{Type: core.BlockText, Text: "The parser is lenient now."}}}})
	c.finish("op1", "completed")
	v = c.view()
	expectInOrder(t, v.transcript, "Fix the parser", "Reading the grammar", "1 read", "The parser is lenient now.")
	if v.status != "done" {
		t.Fatalf("status after the run = %q, want done", v.status)
	}

	c.quit()
}

func TestTerminalConversationCancelKeepsOutputAndReturnsQueuedText(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	c := startConversation(t, newMemorySession(), terminalapi.StateResult{SessionID: "memory"})

	c.say("Rename everything")
	c.expectCall(memoryCall{method: "prompt", text: "Rename everything"})
	c.start("op1")
	c.stream("Renaming the first")
	c.view()
	c.say("only the tests")
	c.expectCall(memoryCall{method: "queue", id: "op1", text: "only the tests"})

	c.press(tui.Key{Name: "esc"})
	c.expectCall(memoryCall{method: "abort", id: "op1"})
	if v := c.view(); v.status != "working" || strings.Contains(v.transcript, "Operation aborted.") {
		t.Fatalf("the run ended before the backend said so: %+v", v)
	}
	c.finish("op1", "aborted", 7)
	v := c.view()
	expectInOrder(t, v.transcript, "Rename everything", "Renaming the first", "Operation aborted.")
	if v.status != "idle" {
		t.Fatalf("status after cancelling = %q, want idle", v.status)
	}
	if !strings.Contains(v.box, "only the tests") {
		t.Fatalf("the undelivered message is not back in the input box: %q", v.box)
	}

	c.press(tui.Key{Name: "enter"})
	c.expectCall(memoryCall{method: "prompt", text: "only the tests"})
}

func TestTerminalConversationCancelClosesOpenQuestion(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	c := startConversation(t, newMemorySession(), terminalapi.StateResult{SessionID: "memory"})

	c.say("Clean up")
	c.expectCall(memoryCall{method: "prompt", text: "Clean up"})
	c.start("op1")
	c.s.notes <- terminalapi.Notification{Type: "question", Question: &terminalapi.QuestionEvent{
		OperationID: "op1", QuestionID: "q1", Question: "Delete the cache?", Choices: []core.Choice{{Label: "Yes"}},
	}}
	c.view()
	c.press(tui.Key{Name: "ctrl+c"})
	c.expectCall(memoryCall{method: "abort", id: "op1"})
	c.closeQuestion("op1", "q1", "cancelled")
	c.finish("op1", "aborted")
	if v := c.view(); v.question != "" || v.status != "idle" {
		t.Fatalf("after cancelling: question %q, status %q; want none, idle", v.question, v.status)
	}

	c.say("Keep it")
	c.expectCall(memoryCall{method: "prompt", text: "Keep it"})
}

func TestTerminalConversationResumesHistoryAndLiveRun(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	first := startConversation(t, newMemorySession(), terminalapi.StateResult{SessionID: "memory"})
	first.say("Explain the cache")
	first.expectCall(memoryCall{method: "prompt", text: "Explain the cache"})
	first.quit()

	op := "op2"
	s := newMemorySession(textMsg(core.RoleUser, "Explain the cache"), textMsg(core.RoleAssistant, "It keeps rows."))
	c := startConversation(t, s, terminalapi.StateResult{
		SessionID: "memory", Running: true, OperationID: &op,
		Live: &terminalapi.LiveState{Text: "Checking evic"},
		PendingQuestions: []terminalapi.QuestionEvent{{
			OperationID: op, QuestionID: "q9", Question: "Delete old rows?", Choices: []core.Choice{{Label: "Yes"}},
		}},
	})
	v := c.await("the stored reply", func(v shownView) bool { return strings.Contains(v.transcript, "It keeps rows.") })
	if !strings.Contains(v.question, "Delete old rows?") || v.status != "blocked" {
		t.Fatalf("the pending question is not open: %+v", v)
	}

	c.press(tui.Key{Name: "esc"})
	c.expectCall(memoryCall{method: "dismiss", id: "q9"})
	c.closeQuestion(op, "q9", "dismissed")
	c.stream("tion now.")
	c.finish(op, "completed")
	expectInOrder(t, c.view().transcript, "It keeps rows.", "Checking eviction now.")

	c.press(tui.Key{Name: "up"})
	if v = c.view(); !strings.Contains(v.box, "Explain the cache") {
		t.Fatalf("Up does not recall the prompt of the earlier session: %q", v.box)
	}
}

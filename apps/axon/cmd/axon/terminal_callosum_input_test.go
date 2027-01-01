package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// startCallosumConversation is a user at a terminal on a Callosum host, with
// the run "one" active.
func startCallosumConversation(t *testing.T) (*callosumHost, *conversation) {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	h, s := startCallosumSession(t)
	c := converse(t, &memorySession{notes: s.notes}, s, sessionTarget{dir: h.workspace}, terminalapi.StateResult{Cwd: h.workspace, RuntimeUpdates: true})
	c.say("one")
	c.expectStart(h, "one")
	return h, c
}

func (c *conversation) expectStart(h *callosumHost, want string) client.StartRequest {
	c.t.Helper()
	req := callosumReceive(c.t, h.starts, "start of "+want)
	if req.Prompt != want {
		c.t.Fatalf("started %q, want %q", req.Prompt, want)
	}
	c.await("the run "+want, func(v shownView) bool { return v.status == "working" })
	return req
}

func (c *conversation) followUp(text string) {
	c.t.Helper()
	c.typeText(text)
	c.press(tui.Key{Name: "enter", Alt: true})
}

// queueText is what the rows above the input box show.
func (c *conversation) queueText() string {
	c.t.Helper()
	rows := make(chan string, 1)
	c.s.notes <- terminalapi.Notification{ApplyReply: func() { rows <- plainText(c.ui.waitingRows(80)) }}
	return callosumReceive(c.t, rows, "queue rows")
}

func (c *conversation) expectNoStart(h *callosumHost) {
	c.t.Helper()
	c.view()
	select {
	case req := <-h.starts:
		c.t.Fatalf("started %q", req.Prompt)
	default:
	}
}

func steeredFrame(cursor uint64, id string) client.Frame {
	return client.Frame{Cursor: cursor, Event: &client.Event{Kind: client.EventSteering, Steering: &client.Steering{Phase: "delivered", ID: id}}}
}

func completed(cursor uint64) client.Frame {
	return outcomeFrame(cursor, client.Result{Outcome: "completed"})
}

func TestCallosumEnterSteersTheActiveRun(t *testing.T) {
	h, c := startCallosumConversation(t)
	c.say("staging")
	req := callosumReceive(t, h.steers, "steering")
	if req.Message != "staging" || req.RequestID == "" {
		t.Fatalf("steering = %+v", req)
	}
	v := c.await("the accepted correction", func(shownView) bool { return strings.Contains(c.queueText(), "This turn  staging") })
	if strings.Contains(v.transcript, "staging") {
		t.Fatalf("an undelivered correction is in the transcript:\n%s", v.transcript)
	}

	c.press(tui.Key{Name: "up", Alt: true})
	if v = c.view(); strings.Contains(v.box, "staging") || !strings.Contains(v.transcript, "cannot be taken back") {
		t.Fatalf("Alt+Up on a sent correction: %+v", v)
	}

	h.frames <- steeredFrame(1, "steer-staging")
	h.frames <- textFrame(2, "Using it.\n\n")
	v = c.await("the reply", func(v shownView) bool { return strings.Contains(v.transcript, "Using it.") })
	expectInOrder(t, v.transcript, "staging", "Using it.")
	if got := c.queueText(); got != "" {
		t.Fatalf("a delivered correction still waits: %q", got)
	}
	h.frames <- completed(3)
	c.await("the end", func(v shownView) bool { return v.status == "done" })
	c.expectNoStart(h)
}

func TestCallosumDeliveryBeforeTheSteeringResponse(t *testing.T) {
	h, c := startCallosumConversation(t)
	release := make(chan struct{})
	h.mu.Lock()
	h.steer = func(w http.ResponseWriter, _ client.SteerRequest) {
		<-release
		_ = json.NewEncoder(w).Encode(client.SteerResponse{SteeringID: "s1", State: "pending"})
	}
	h.mu.Unlock()
	c.say("staging")
	callosumReceive(t, h.steers, "steering")
	h.frames <- steeredFrame(1, "s1")
	h.frames <- completed(2)
	close(release)
	v := c.await("the end", func(v shownView) bool { return v.status == "done" })
	expectInOrder(t, v.transcript, "one", "staging")
	if strings.Contains(v.box, "staging") || c.queueText() != "" {
		t.Fatalf("a delivered correction came back: %q, %q", v.box, c.queueText())
	}
}

func TestCallosumRefusedSteeringReturnsToTheInput(t *testing.T) {
	h, c := startCallosumConversation(t)
	h.mu.Lock()
	h.steer = func(w http.ResponseWriter, _ client.SteerRequest) {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": client.CodeNotSteerable, "message": "the run is finishing"}})
	}
	h.mu.Unlock()
	c.say("staging")
	v := c.await("the refused text", func(v shownView) bool { return strings.Contains(v.box, "staging") })
	if c.queueText() != "" || !strings.Contains(v.transcript, "finishing") {
		t.Fatalf("queue %q, transcript:\n%s", c.queueText(), v.transcript)
	}
}

// The run's end asks the host again about corrections whose delivery the
// terminal did not see.
func TestCallosumRunEndSettlesCorrections(t *testing.T) {
	for state, want := range map[string]struct{ inBox, inTranscript, unknown bool }{
		"undelivered": {inBox: true},
		"delivered":   {inTranscript: true},
		"pending":     {inBox: true, unknown: true},
	} {
		t.Run(state, func(t *testing.T) {
			h, c := startCallosumConversation(t)
			c.say("staging")
			first := callosumReceive(t, h.steers, "steering")
			c.await("the accepted correction", func(shownView) bool { return c.queueText() != "" })
			h.mu.Lock()
			h.steer = func(w http.ResponseWriter, _ client.SteerRequest) {
				_ = json.NewEncoder(w).Encode(client.SteerResponse{SteeringID: "steer-staging", Duplicate: true, State: state})
			}
			h.mu.Unlock()
			h.frames <- outcomeFrame(1, client.Result{Outcome: "cancelled"})
			v := c.await("the end", func(v shownView) bool { return v.status == "idle" })
			if again := callosumReceive(t, h.steers, "state request"); again != first {
				t.Fatalf("asked with %+v, want the same request %+v", again, first)
			}
			if strings.Contains(v.box, "staging") != want.inBox || strings.Contains(v.transcript, "staging") != want.inTranscript ||
				strings.Contains(v.transcript, "unknown whether") != want.unknown || c.queueText() != "" {
				t.Fatalf("want %+v, got %+v, queue %q", want, v, c.queueText())
			}
		})
	}
}

func TestCallosumResendsAnUnconfirmedCorrection(t *testing.T) {
	h, s := startCallosumSession(t)
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	h.steer = func(http.ResponseWriter, client.SteerRequest) { panic(http.ErrAbortHandler) }
	steer := func() error {
		return s.QueueInput(t.Context(), "run-one", core.QueuedMessage{Text: "staging"}, func(int64, error) {})
	}
	if err := steer(); err == nil || !strings.Contains(err.Error(), "may have accepted") {
		t.Fatalf("err = %v", err)
	}
	h.mu.Lock()
	h.steer = nil
	h.mu.Unlock()
	if err := steer(); err != nil {
		t.Fatal(err)
	}
	first := callosumReceive(t, h.steers, "steering")
	for range 2 {
		if again := callosumReceive(t, h.steers, "resend"); again != first {
			t.Fatalf("resent %+v, want %+v", again, first)
		}
	}
}

func TestCallosumFollowUpsRunOneByOneAfterSuccess(t *testing.T) {
	h, c := startCallosumConversation(t)
	c.followUp("two")
	c.followUp("three")
	if got := c.queueText(); !strings.Contains(got, "only in this terminal") || !strings.Contains(got, "two") || !strings.Contains(got, "three") {
		t.Fatalf("queue rows = %q", got)
	}
	c.typeText("draft")
	c.expectNoStart(h)
	h.frames <- completed(1)
	if req := c.expectStart(h, "two"); req.ConversationID != "conv" {
		t.Fatalf("follow-up went to conversation %q", req.ConversationID)
	}
	if got := c.queueText(); strings.Contains(got, "two") || !strings.Contains(got, "three") {
		t.Fatalf("queue rows = %q", got)
	}
	h.frames <- completed(1)
	c.expectStart(h, "three")
	h.frames <- completed(1)
	v := c.await("the end", func(v shownView) bool { return v.status == "done" })
	expectInOrder(t, v.transcript, "one", "two", "three")
	if !strings.Contains(v.box, "draft") {
		t.Fatalf("the draft is gone: %q", v.box)
	}
	select {
	case req := <-h.steers:
		t.Fatalf("a follow-up was sent as steering: %+v", req)
	default:
	}
}

func TestCallosumFollowUpsReturnWhenTheRunDoesNotSucceed(t *testing.T) {
	for _, outcome := range []string{"cancelled", "failed", "incomplete", "interrupted"} {
		t.Run(outcome, func(t *testing.T) {
			h, c := startCallosumConversation(t)
			c.followUp("two")
			c.followUp("three")
			c.typeText("draft")
			h.frames <- outcomeFrame(1, client.Result{Outcome: outcome})
			v := c.await("the end", func(v shownView) bool { return v.status != "working" })
			expectInOrder(t, v.box, "two", "three", "draft")
			if got := c.queueText(); got != "" {
				t.Fatalf("still queued: %q", got)
			}
			c.expectNoStart(h)
		})
	}
}

func TestCallosumAltUpTakesBackFollowUps(t *testing.T) {
	h, c := startCallosumConversation(t)
	c.followUp("two")
	c.followUp("three")
	c.press(tui.Key{Name: "up", Alt: true})
	v := c.view()
	expectInOrder(t, v.box, "two", "three")
	h.frames <- completed(1)
	c.await("the end", func(v shownView) bool { return v.status == "done" })
	c.expectNoStart(h)
}

func TestCallosumFollowUpThatCannotStartReturns(t *testing.T) {
	h, c := startCallosumConversation(t)
	c.followUp("two")
	c.followUp("three")
	h.mu.Lock()
	h.dropStart = 2
	h.mu.Unlock()
	h.frames <- completed(1)
	first := callosumReceive(t, h.starts, "start")
	callosumReceive(t, h.starts, "resend")
	v := c.await("the returned text", func(v shownView) bool { return strings.Contains(v.box, "two") })
	if strings.Contains(v.box, "three") || !strings.Contains(c.queueText(), "three") {
		t.Fatalf("box %q, queue %q; want two in the box and three still waiting", v.box, c.queueText())
	}
	c.expectNoStart(h)
	c.press(tui.Key{Name: "enter"})
	if again := c.expectStart(h, "two"); again.RequestID != first.RequestID {
		t.Fatal("the unconfirmed prompt was sent as a new request")
	}
}

func TestCallosumQuitAsksBeforeDroppingFollowUps(t *testing.T) {
	quit := map[string]func(*conversation){
		"ctrl+d":  func(c *conversation) { c.press(tui.Key{Name: "ctrl+d"}) },
		"ctrl+e":  func(c *conversation) { c.press(tui.Key{Name: "ctrl+e"}) },
		"/quit":   func(c *conversation) { c.say("/quit ") },
		"/detach": func(c *conversation) { c.say("/detach ") },
	}
	for name, leave := range quit {
		t.Run(name, func(t *testing.T) {
			_, c := startCallosumConversation(t)
			c.followUp("two")
			leave(c)
			if v := c.view(); !strings.Contains(v.transcript, "1 unsent follow-up") || !strings.Contains(c.queueText(), "two") {
				t.Fatalf("no warning, or the follow-up is gone:\n%s", v.transcript)
			}
			leave(c)
			if code := callosumReceive(t, c.exit, "exit"); code != 0 {
				t.Fatalf("exit code %d", code)
			}
			var out strings.Builder
			c.ui.printUnsent(&out)
			if !strings.Contains(out.String(), "not sent") || !strings.Contains(out.String(), "two") {
				t.Fatalf("leaving printed %q", out.String())
			}
		})
	}
}

func TestCallosumCtrlEEditsTheDraft(t *testing.T) {
	for name, running := range map[string]bool{"idle": false, "running": true} {
		t.Run(name, func(t *testing.T) {
			a := hostedShortcutUI()
			a.running = running
			a.editor.SetTextAt("first line\nsecond", 1)
			a.key(tui.Key{Name: "ctrl+e"})
			a.key(tui.Key{Rune: '!'})
			if got := a.editor.Text(); a.quitting || got != "first line!\nsecond" {
				t.Fatalf("after Ctrl+E: quitting %v, draft %q", a.quitting, got)
			}
		})
	}
}

func TestCallosumCtrlEKeepsAnAttachmentOnlyDraft(t *testing.T) {
	a := hostedShortcutUI()
	if err := a.editor.AddAttachment(core.Image{Name: "image.png"}); err != nil {
		t.Fatal(err)
	}
	a.key(tui.Key{Name: "ctrl+e"})
	if a.quitting || !a.editor.HasAttachments() {
		t.Fatalf("after Ctrl+E: quitting %v, attachment kept %v", a.quitting, a.editor.HasAttachments())
	}
}

func TestCallosumCtrlEDetachesWithAnEmptyPrompt(t *testing.T) {
	a := hostedShortcutUI()
	a.key(tui.Key{Name: "ctrl+e"})
	if !a.quitting || a.picker != nil {
		t.Fatalf("after Ctrl+E: quitting %v, picker open %v", a.quitting, a.picker != nil)
	}
}

func TestCallosumInputWhileARunStarts(t *testing.T) {
	a := hostedShortcutUI()
	a.sending = true
	a.editor.SetText("correct it")
	a.key(tui.Key{Name: "enter"})
	if a.editor.Text() != "correct it" {
		t.Fatalf("Enter lost the text: %q", a.editor.Text())
	}
	a.key(tui.Key{Name: "enter", Alt: true})
	if a.editor.Text() != "" || len(a.localNext) != 1 || a.localNext[0].Text != "correct it" {
		t.Fatalf("Alt+Enter: editor %q, waiting %+v", a.editor.Text(), a.localNext)
	}
}

func TestCallosumHintNamesTheRunKeys(t *testing.T) {
	a := hostedShortcutUI()
	a.screen.EndStart()
	hint := func() string { return plainText([]string{a.idleHint("")}) }
	if got := hint(); got != "Callosum" {
		t.Errorf("idle hint = %q", got)
	}
	a.running = true
	if got := hint(); !strings.Contains(got, "Callosum · enter steer · alt+enter queue") || strings.Contains(got, "alt+↑") {
		t.Errorf("run hint = %q", got)
	}
	a.queued = []core.QueuedMessage{{Display: "sent"}}
	if got := hint(); strings.Contains(got, "alt+↑") {
		t.Errorf("hint offers to take back a sent correction: %q", got)
	}
	a.localNext = []core.QueuedMessage{{Display: "next"}}
	if got := hint(); !strings.Contains(got, "alt+↑ edit queue") {
		t.Errorf("hint hides Alt+Up: %q", got)
	}
}

func TestCallosumHintFitsItsRoom(t *testing.T) {
	a := hostedShortcutUI()
	a.screen.EndStart()
	a.localNext = []core.QueuedMessage{{Display: "next"}}
	for _, running := range []bool{false, true} {
		a.running = running
		for a.width = 1; a.width <= 100; a.width++ {
			const left = "Model"
			room := max(0, tui.HintRoom(a.boxWidth(), left))
			if got := a.idleHint(left); tui.TextWidth(got) > room {
				t.Errorf("width %d, running %v: hint %q is wider than %d", a.width, running, got, room)
			}
		}
	}
}

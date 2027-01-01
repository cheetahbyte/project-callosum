package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

type asideCall struct {
	ctx      context.Context
	question string
	reply    chan asideResult
}

func (c asideCall) answer(text string, err error) { c.reply <- asideResult{text, err} }

type asideSession struct {
	coreSession
	calls chan asideCall
}

func (s asideSession) Aside(ctx context.Context, question string) (string, core.Usage, error) {
	c := asideCall{ctx, question, make(chan asideResult, 1)}
	s.calls <- c
	select {
	case r := <-c.reply:
		return r.answer, core.Usage{}, r.err
	case <-ctx.Done():
		return "", core.Usage{}, ctx.Err()
	}
}

type btwHost struct {
	t     *testing.T
	calls chan asideCall
}

func btwUI(t *testing.T) (*attachUI, btwHost) {
	t.Helper()
	a := hostedShortcutUI()
	h := btwHost{t, make(chan asideCall, 4)}
	a.client = asideSession{calls: h.calls}
	t.Cleanup(a.closeHostedBtw)
	return a, h
}

func (h btwHost) asked(question string) asideCall {
	h.t.Helper()
	c := callosumReceive(h.t, h.calls, "side question "+question)
	if c.question != question {
		h.t.Fatalf("asked %q, want %q", c.question, question)
	}
	return c
}

func nextRPCResult(t *testing.T, a *attachUI) attachRPCResult {
	t.Helper()
	select {
	case r := <-a.rpcResults:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("no result arrived")
	}
	return attachRPCResult{}
}

var asideSGR = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func asideText(a *attachUI, width, maxRows int) string {
	return asideSGR.ReplaceAllString(strings.Join(a.hostedBtwPanel().RenderMenu(width, maxRows), "\n"), "")
}

func TestBtwEscCancelsThePendingSideQuestionOnce(t *testing.T) {
	a, h := btwUI(t)
	before := a.screen.NextSeq()
	a.hostedBtw("what is this?")
	asked := h.asked("what is this?")
	if panel := asideText(a, 60, 10); !strings.Contains(panel, "what is this?") || !strings.Contains(panel, "Waiting for an answer") {
		t.Fatalf("waiting panel: %q", panel)
	}
	side := a.btw
	if !a.hostedBtwKey(tui.Key{Name: "esc"}) {
		t.Fatal("Esc did not take the pending side question")
	}
	if a.btw != nil || a.hostedBtwKey(tui.Key{Name: "esc"}) {
		t.Fatal("the side question is still pending, so the next Esc would not reach the run")
	}
	if asked.ctx.Err() == nil {
		t.Fatal("Esc left the side question running")
	}
	if side.view == nil || a.screen.NextSeq() != before {
		t.Fatal("opening or cancelling the aside wrote to the transcript")
	}
}

func TestBtwRefusesASecondQuestionWhileOneIsPending(t *testing.T) {
	a, h := btwUI(t)
	a.hostedBtw("one")
	h.asked("one")
	first := a.btw
	a.hostedBtw("two")
	if a.btw != first || !first.pending {
		t.Fatal("a second side question replaced the pending one")
	}
}

func TestBtwAnswerStaysInThePanelDuringAStreamingReply(t *testing.T) {
	a, h := btwUI(t)
	a.mdStarted = true
	before := a.screen.NextSeq()
	a.hostedBtw("why go?")
	h.asked("why go?").answer("Because it is **simple**.", nil)
	nextRPCResult(t, a).fn()
	panel := asideText(a, 60, 10)
	if !strings.Contains(panel, "why go?") || !strings.Contains(panel, "Because it is simple.") || strings.Contains(panel, "Waiting") || a.btw.pending {
		t.Fatalf("answered panel: %q", panel)
	}
	if !a.hostedBtwKey(tui.Key{Name: "esc"}) || a.btw != nil {
		t.Fatal("Esc did not close the answered panel")
	}
	if a.screen.NextSeq() != before {
		t.Fatal("the side answer was committed to the transcript")
	}
}

func TestBtwAnswerForAClosedAsideIsDropped(t *testing.T) {
	a, h := btwUI(t)
	a.hostedBtw("q")
	h.asked("q").answer("stale", nil)
	r := nextRPCResult(t, a)
	a.closeHostedBtw()
	before := a.screen.NextSeq()
	r.fn()
	if a.btw != nil || a.screen.NextSeq() != before {
		t.Fatal("a stale answer was shown")
	}
}

func TestBtwCanBeAskedAgainAfterAFailure(t *testing.T) {
	a, h := btwUI(t)
	a.hostedBtw("q")
	h.asked("q").answer("", errors.New("rate limited"))
	nextRPCResult(t, a).fn()
	if panel := asideText(a, 80, 10); !strings.Contains(panel, "Side question failed") || !strings.Contains(panel, "rate limited") {
		t.Fatalf("failed panel: %q", panel)
	}
	a.hostedBtw("again")
	h.asked("again")
	if a.btw == nil || !a.btw.pending {
		t.Fatal("asking again after a failure started no side question")
	}
}

func TestBtwScrollsTheWrappedAnswer(t *testing.T) {
	a := &attachUI{screen: tui.NewScreen(nil), editor: tui.NewEditor(nil), width: 80}
	a.btw = &hostedAside{cancel: func() {}, view: asideView("short question",
		&asideResult{answer: "first line of the long answer keeps going\n\nlast paragraph"}, false, false, false)}
	if got := asideText(a, 23, 3); !strings.Contains(got, "first line") || strings.Contains(got, "long answer") {
		t.Fatalf("first page: %q", got)
	}
	if !a.hostedBtwKey(tui.Key{Name: "down"}) {
		t.Fatal("Down did not scroll the aside")
	}
	if got := asideText(a, 23, 3); strings.Contains(got, "short question") || !strings.Contains(got, "the long") {
		t.Fatalf("after Down: %q", got)
	}
	for range 3 {
		a.hostedBtwKey(tui.Key{Name: "pagedown"})
	}
	if got := asideText(a, 23, 3); !strings.Contains(got, "last paragraph") {
		t.Fatalf("after PgDn: %q", got)
	}
	for range 3 {
		a.hostedBtwKey(tui.Key{Name: "pageup"})
	}
	if got := asideText(a, 23, 3); !strings.Contains(got, "short question") {
		t.Fatalf("after PgUp: %q", got)
	}
}

func TestOpeningAnotherPanelCancelsThePendingAside(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(*attachUI)
	}{
		{"agents", (*attachUI).hostedAgents},
		{"tasks", func(a *attachUI) { a.hostedTasks("") }},
		{"question", func(a *attachUI) { a.openQuestion(&terminalapi.QuestionEvent{QuestionID: "q1"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := btwUI(t)
			a.client = nil
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a.btw = &hostedAside{cancel: cancel, pending: true}
			tc.open(a)
			if ctx.Err() != context.Canceled || a.btw != nil {
				t.Fatal("opening a panel did not cancel and close the aside")
			}
		})
	}
}

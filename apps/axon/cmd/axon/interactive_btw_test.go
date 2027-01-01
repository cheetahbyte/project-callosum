package main

import (
	"context"
	"encoding/json"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/rpc"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// btwHost is the far end of an attached client's connection.
type btwHost struct {
	t   *testing.T
	dec *json.Decoder
	enc *json.Encoder
}

func btwUI(t *testing.T) (*attachUI, btwHost) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	if err := server.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	a := &attachUI{screen: tui.NewScreen(nil), width: 80, editor: tui.NewEditor(nil), md: tui.NewMarkdown(80),
		term: &tui.Terminal{}, client: axonSession{Client: rpc.NewClient(client, client)}, rpcResults: make(chan attachRPCResult, 4)}
	t.Cleanup(a.closeHostedBtw)
	return a, btwHost{t, json.NewDecoder(server), json.NewEncoder(server)}
}

// asked reads the next aside request and returns its ID.
func (h btwHost) asked(question string) int {
	h.t.Helper()
	var req struct {
		ID     int
		Method string
		Params struct{ Question string }
	}
	if err := h.dec.Decode(&req); err != nil || req.Method != "aside" || req.Params.Question != question {
		h.t.Fatalf("aside request = %+v (%v), want %q", req, err, question)
	}
	return req.ID
}

func (h btwHost) send(v any) {
	h.t.Helper()
	if err := h.enc.Encode(v); err != nil {
		h.t.Fatal(err)
	}
}

func (h btwHost) answer(id int, asideID, answer string) {
	h.send(map[string]any{"id": id, "result": map[string]string{"aside_id": asideID}})
	h.send(map[string]string{"type": "aside_finished", "aside_id": asideID, "answer": answer})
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
	h.asked("what is this?")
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
	h.answer(h.asked("why go?"), "c1/a1", "Because it is **simple**.")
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
	h.answer(h.asked("q"), "c1/a1", "stale")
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
	h.send(map[string]any{"id": h.asked("q"), "error": map[string]any{"code": "failed", "message": "rate limited"}})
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

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

type transferCall struct {
	instructions string
	reply        chan string
	gone         <-chan struct{}
}

func serveTransfer(t *testing.T, h *callosumHost, kind string) <-chan transferCall {
	t.Helper()
	calls := make(chan transferCall, 1)
	h.handler.(*http.ServeMux).HandleFunc("POST /v1/conversations/conv/"+kind, func(w http.ResponseWriter, r *http.Request) {
		var req client.TransferRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = r.Body.Read(make([]byte, 1))
		call := transferCall{instructions: req.Instructions, reply: make(chan string), gone: r.Context().Done()}
		calls <- call
		select {
		case text := <-call.reply:
			if text == "" {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":{"code":"internal","message":"the model returned an empty summary"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 1, "summary": text, "before_bytes": 20480, "after_bytes": 1024})
		case <-r.Context().Done():
		}
	})
	return calls
}

func TestCompactKeepsTheConversationAndSendsWhatWaited(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	calls := serveTransfer(t, h, "compact")
	c.say("/compact keep the plan")
	call := callosumReceive(t, calls, "compaction")
	if call.instructions != "keep the plan" {
		t.Errorf("instructions = %q", call.instructions)
	}
	c.await("the operation", func(v shownView) bool { return v.status == "working" })
	c.say("next step")
	if len(h.starts) != 0 || len(h.steers) != 0 {
		t.Fatal("input during the compaction reached the host")
	}
	call.reply <- "short"
	if req := c.expectStart(h, "next step"); req.ConversationID != "conv" || req.HandoffOf != "" {
		t.Errorf("start = %+v, want conversation conv", req)
	}
	expectInOrder(t, c.view().transcript, "Context compacted from 20.0 KiB to 1.0 KiB.", "next step")
	h.frames <- completed(1)
	c.await("the end", func(v shownView) bool { return v.status == "done" })
}

func TestStoppedTransfersReturnWaitingInput(t *testing.T) {
	for _, kind := range []string{"compact", "handoff"} {
		for _, end := range []string{"cancelled", "failed"} {
			t.Run(kind+" "+end, func(t *testing.T) {
				h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
				calls := serveTransfer(t, h, kind)
				c.inspect(func(a *attachUI) {
					a.openSession = func(context.Context, sessionTarget) openedSession {
						t.Error("opened another session")
						return openedSession{err: context.Canceled}
					}
				})
				c.say("/" + kind)
				call := callosumReceive(t, calls, kind)
				c.await("the operation", func(v shownView) bool { return v.status == "working" })
				c.say("my next step")
				want := "the model returned an empty summary"
				if end == "cancelled" {
					want = "Operation aborted."
					c.press(tui.Key{Name: "esc"})
					callosumReceive(t, call.gone, "cancellation at the host")
				} else {
					call.reply <- ""
				}
				v := c.await("the draft", func(v shownView) bool {
					return strings.Contains(v.box, "my next step") && strings.Contains(v.transcript, want)
				})
				expectInOrder(t, v.transcript, want)
				c.await("an idle session", func(shownView) bool {
					idle := false
					c.inspect(func(a *attachUI) { idle = !a.running && !a.sending && !a.handoff })
					return idle
				})
				c.press(tui.Key{Name: "enter"})
				if req := c.expectStart(h, "my next step"); req.ConversationID != "conv" {
					t.Errorf("start = %+v, want conversation conv", req)
				}
				h.frames <- completed(1)
				c.await("the end", func(v shownView) bool { return v.status == "done" })
			})
		}
	}
}

func TestHandoffContinuesInANewConversationWithUnsentInput(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	calls := serveTransfer(t, h, "handoff")
	c.inspect(func(a *attachUI) {
		a.openSession = func(ctx context.Context, target sessionTarget) openedSession {
			conn, err := client.Open(ctx, client.Options{Socket: h.socket})
			if err != nil {
				return openedSession{err: err}
			}
			s := newCallosumSession(ctx, conn)
			hello, err := s.hello(ctx, target)
			return openedSession{client: s, hello: hello, err: err}
		}
	})
	c.say("/handoff the tests")
	call := callosumReceive(t, calls, "handoff")
	if call.instructions != "the tests" {
		t.Errorf("instructions = %q", call.instructions)
	}
	c.await("the operation", func(v shownView) bool { return v.status == "working" })
	c.say("then this")
	c.typeText("half a draft")
	call.reply <- "SUMMARY of the work"
	req := callosumReceive(t, h.starts, "start of the new conversation")
	if req.ConversationID != "" || req.HandoffOf != "conv" || req.HandoffSummary != "SUMMARY of the work" || req.Prompt != handoffPrompt {
		t.Fatalf("start = %+v", req)
	}
	callosumReceive(t, c.exit, "end of the old session")
	next := c.ui.nextUI
	t.Cleanup(next.closeSession)
	if len(next.localNext) != 1 || next.localNext[0].Text != "then this" || next.editor.Text() != "half a draft" {
		t.Errorf("carried follow-ups %+v and draft %q", next.localNext, next.editor.Text())
	}
	rows, _ := next.screen.Transcript().View(80, 200)
	joined := func(text string) string { return strings.Join(strings.Fields(text), "") }
	expectInOrder(t, joined(plainText(rows)), joined("Handoff from conversation conv"), joined("⏺ SUMMARY of the work"), joined(handoffPrompt))
}

func TestTransfersNeedASavedIdleConversation(t *testing.T) {
	h, s := startCallosumSession(t)
	if err := s.Compact(t.Context(), ""); err == nil {
		t.Errorf("compacting an empty conversation = %v", err)
	}
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Handoff(t.Context(), "", func(terminalapi.HandoffResult, error) { t.Error("the handoff started") }); err == nil {
		t.Errorf("handing off during a run = %v", err)
	}
	h.frames <- completed(1)
}

func TestCommandsKeepAttachedImages(t *testing.T) {
	a, _ := coreUI()
	if err := a.editor.AddAttachment(core.Image{MIME: "image/png", Data: []byte("png")}); err != nil {
		t.Fatal(err)
	}
	a.submit("/compact", modeSend)
	if !a.editor.HasAttachments() {
		t.Error("the command dropped the attached image")
	}
}

func TestHistoryMarksWhereTheContextWasCompacted(t *testing.T) {
	records := callosumRecords(&client.DetailedTurn{Prompt: "one", Answer: "done", Outcome: "completed", Compacted: true}, callosumTurnSpan)
	last := records[len(records)-1]
	if !last.Compacted || last.Message != nil || !last.Boundary || last.Pos <= records[len(records)-2].Pos || callosumRecordBytes(last) != 0 {
		t.Errorf("records = %+v", records)
	}
}

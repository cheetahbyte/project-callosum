package main

import (
	"context"
	"errors"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestCompletionNotificationUsesLatestAnswer(t *testing.T) {
	a := &attachUI{task: "Please fix the tests"}
	for _, text := range []string{"First answer", "The tests now pass.\nFixed the failing assertion."} {
		e := core.Event{Kind: core.EvAssistant, Message: textMsg(core.RoleAssistant, text)}

		a.event(e)
	}
	got := runOutcome(nil, a.answer)
	if got.State != "done" || got.Msg != "The tests now pass. Fixed the failing assertion." || strings.Contains(got.Msg, a.task) {
		t.Errorf("completion status = %+v, want the latest answer, not the prompt", got)
	}
}

func TestCompletionPreviewExcludesNonAnswers(t *testing.T) {
	for _, reason := range []core.StopReason{core.StopToolCalls, core.StopAborted, core.StopError} {
		m := textMsg(core.RoleAssistant, "not a completed answer")
		m.StopReason = reason
		if got := runAnswer(m); got != "" {
			t.Errorf("stop %q: preview %q", reason, got)
		}
	}
	if got := runAnswer(nil); got != "" {
		t.Errorf("nil reply: %q", got)
	}
	m := &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockThinking, Text: "private thinking"}}}
	if got := runAnswer(m); got != "" {
		t.Errorf("thinking-only reply: %q", got)
	}
	m.Blocks = append(m.Blocks, core.Block{Type: core.BlockText, Text: strings.Repeat("界", 1000)})
	if got := runAnswer(m); utf8.RuneCountInString(got) != 200 || got != strings.Repeat("界", 200) {
		t.Errorf("preview not bounded to 200 answer runes: %q", got)
	}
}

func TestRunOutcomePreservesErrorsAndCancellation(t *testing.T) {
	if got := runOutcome(context.Canceled, "partial answer"); got != (tui.Status{}) {
		t.Errorf("cancelled status = %+v", got)
	}
	if got := runOutcome(errors.New("request failed"), "earlier answer"); got.State != "error" || got.Msg != "request failed" {
		t.Errorf("failure status = %+v", got)
	}
	if got := runOutcome(nil, ""); got.State != "done" || got.Msg != "" {
		t.Errorf("answerless status = %+v", got)
	}
}

func TestLaunchingRunResetsNotificationAnswer(t *testing.T) {
	a := &attachUI{answer: "previous answer"}
	defer a.stopTick()
	a.notify(terminalapi.Notification{Type: "operation_started", OpStarted: &terminalapi.OperationStarted{OperationID: "run1"}})
	if a.answer != "" {
		t.Fatalf("new run retained previous answer: %q", a.answer)
	}
}

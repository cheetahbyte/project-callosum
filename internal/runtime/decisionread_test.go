package runtime_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const decisionAnswer = `Finding: The build passed.
Evidence: The check exited 0.
Recommendation: Keep the current setup.
Alternative: Rerun the check.`

func TestReadDecisionRejectsMalformedAnswersWithoutChangingSavedReplies(t *testing.T) {
	for _, tc := range []struct{ name, reply string }{
		{"prose", "Nothing to do."},
		{"extra line", decisionAnswer + "\nPostscript."},
		{"extra blank line", decisionAnswer + "\n\n"},
		{"missing line", strings.TrimSuffix(decisionAnswer, "\nAlternative: Rerun the check.")},
		{"fence", "```\n" + decisionAnswer + "\n```"},
		{"duplicate", strings.Replace(decisionAnswer, "Alternative:", "Finding:", 1)},
		{"blank value", strings.Replace(decisionAnswer, "The check exited 0.", "\u00a0  ", 1)},
		{"unicode line separator", decisionAnswer + "\u2028extra"},
		{"oversized", decisionAnswer + strings.Repeat("é", 2048)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			a := createAssistant(t, rt, "ada")
			r := assign(t, rt, a.ID, "Investigate a change")
			g := newScripted(t, func(int, wire.Request) string { return answer(tc.reply) })
			work := trigger(t, rt, g, r.ID, "work")
			got, err := rt.ReadDecision(t.Context(), work.RunID)
			want := runtime.DecisionView{Version: 1, RunID: work.RunID, ConversationID: work.ConversationID}
			if err != nil || got != want {
				t.Errorf("available = %t; expected empty decision with the same IDs: %t, %v", got.Available, got == want, err)
			}
			conv, err := rt.ReadConversation(t.Context(), work.ConversationID)
			if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Answer != tc.reply {
				t.Fatalf("ordinary conversation did not preserve the reply: %v", err)
			}
		})
	}
}

func TestReadDecisionIgnoresIntermediateRepliesAndToolResults(t *testing.T) {
	rt, ws, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Investigate a change")
	if err := os.WriteFile(filepath.Join(ws, "fixture.txt"), []byte(decisionAnswer), 0o600); err != nil {
		t.Fatal(err)
	}
	const final = "Nothing to do."
	g := newScripted(t, func(i int, req wire.Request) string {
		if i%2 == 0 {
			beforeTool, _, _ := strings.Cut(answer(decisionAnswer), `],"stopReason"`)
			return beforeTool + "," + callBlock("read-fixture", "read", `{"path":"fixture.txt"}`) + `],"stopReason":"tool_calls"}`
		}
		if !strings.Contains(lastText(req), "Finding: The build passed.") {
			t.Error("fixture tool result did not reach the model")
		}
		if i == 3 {
			return answer(decisionAnswer)
		}
		return answer(final)
	})
	work := trigger(t, rt, g, r.ID, "work")
	got, err := rt.ReadDecision(t.Context(), work.RunID)
	if want := (runtime.DecisionView{Version: 1, RunID: work.RunID, ConversationID: work.ConversationID}); err != nil || got != want {
		t.Fatalf("decision = %+v, %v; want %+v", got, err, want)
	}
	conv, err := rt.ReadConversation(t.Context(), work.ConversationID)
	if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Answer != decisionAnswer+final {
		t.Fatalf("ordinary conversation did not preserve the full reply: %+v, %v", conv, err)
	}
	structured := trigger(t, rt, g, r.ID, "structured")
	got, err = rt.ReadDecision(t.Context(), structured.RunID)
	if err != nil || !got.Available || got.Alternative != "Rerun the check." {
		t.Errorf("the structured final reply was not read exactly: %+v, %v", got, err)
	}
	if n := len(g.requests()); n != 4 {
		t.Fatalf("model requests = %d, want only the two tool requests and two final answers", n)
	}
}

func TestReadDecisionNeverReadsUnattributedOrForeignRuns(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Investigate a change")
	g := newScripted(t, func(int, wire.Request) string { return answer(decisionAnswer) })
	work := trigger(t, rt, g, r.ID, "work")
	var seen events
	result, err := rt.Run(deadline(t), runtime.Request{Prompt: "Continue without assistant attribution", Conversation: work.ConversationID, Model: g.model()}, seen.observe)
	if err != nil || result.Outcome != inference.OutcomeCompleted {
		t.Fatalf("ordinary continuation: %+v, %v", result, err)
	}
	ordinary := seen.accepted(t).RunID
	foreign := reopen(data, t.TempDir())
	for _, tc := range []struct {
		name string
		rt   *runtime.Runtime
		id   string
	}{
		{"ordinary continuation in the same conversation", rt, ordinary},
		{"foreign checkout", foreign, work.RunID},
		{"run prefix", rt, work.RunID[:8]},
		{"trigger ID", rt, work.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.rt.ReadDecision(t.Context(), tc.id)
			if want := (runtime.DecisionView{Version: 1, RunID: tc.id}); err != nil || got != want {
				t.Fatalf("decision = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestReadDecisionDoesNotReadPartialAnswers(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Investigate a change")
	g := newScripted(t, func(int, wire.Request) string {
		return strings.Replace(answer(decisionAnswer), `"stopReason":"stop"`, `"stopReason":"length"`, 1)
	})
	work, res, err := rt.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "partial", Model: g.model()})
	if err != nil || res.Outcome != inference.OutcomeIncomplete || work.RunID == "" {
		t.Fatalf("partial fixture = %+v, %+v, %v", work, res, err)
	}
	conv, err := rt.ReadConversation(t.Context(), work.ConversationID)
	if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Answer != decisionAnswer {
		t.Fatalf("partial answer was not saved: %+v, %v", conv, err)
	}
	got, err := rt.ReadDecision(t.Context(), work.RunID)
	if want := (runtime.DecisionView{Version: 1, RunID: work.RunID, ConversationID: work.ConversationID}); err != nil || got != want {
		t.Fatalf("decision = %+v, %v; want %+v", got, err, want)
	}
}

func TestReadDecisionPinsTheAttributedRunNotTheConversationHead(t *testing.T) {
	rt, ws, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Investigate a change")
	g := newScripted(t, func(i int, _ wire.Request) string {
		if i == 0 {
			return answer(strings.ReplaceAll(decisionAnswer, "\n", "\r\n") + "\r\n")
		}
		return answer(`Finding: Later answer
Evidence: Later evidence
Recommendation: Later recommendation
Alternative: Later alternative`)
	})
	first := trigger(t, rt, g, r.ID, "first")
	if _, _, err := rt.FollowUpResponsibility(deadline(t), r.ID, "What changed?", runtime.ResponsibilityFollowUpOptions{Model: g.model()}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.EndResponsibility(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	got, err := reopen(data, ws).ReadDecision(t.Context(), first.RunID)
	want := runtime.DecisionView{Version: 1, RunID: first.RunID, ConversationID: first.ConversationID, Available: true,
		Finding: "The build passed.", Evidence: "The check exited 0.", Recommendation: "Keep the current setup.", Alternative: "Rerun the check."}
	if err != nil || got != want {
		t.Fatalf("decision = %+v, %v; want %+v", got, err, want)
	}
	if n := len(g.requests()); n != 2 {
		t.Fatalf("reading a decision sent a model request: %d total", n)
	}
}

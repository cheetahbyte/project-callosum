package runtime

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const maxDecisionBytes = 4096

// finish preserves the ordinary answer and records just enough extra text
// to read an exact decision from completed assistant work later.
func (d admission) finish(ctx context.Context, pending *history.Pending, result inference.Result, outcome string) error {
	if plan := d.continuationPlan; plan != nil && plan.NextStep != "" && outcome == "completed" && strings.TrimSpace(result.FinalReply) != "" {
		plan.ReportRunID = pending.RunID
		pending.Continuation = plan
	}
	var candidate string
	if (d.assistantTriggerID != "" || d.assistantRoute != nil) && len(result.FinalReply) <= maxDecisionBytes {
		candidate = result.FinalReply
	}
	return pending.FinishTranscript(ctx, result.Text, outcome, runFailure(result, outcome), candidate, result.CommentaryEnds)
}

func runFailure(result inference.Result, outcome string) string {
	switch {
	case result.Failure != nil:
		return result.Failure.Error()
	case outcome == string(inference.OutcomeFailed):
		return "the run failed before a reason was recorded; check the work history before continuing"
	}
	return ""
}

// DecisionView is a versioned decision read for one exact run.
type DecisionView struct {
	Version        int    `json:"version"`
	RunID          string `json:"run_id"`
	ConversationID string `json:"conversation_id"`
	Available      bool   `json:"available"`
	Finding        string `json:"finding"`
	Evidence       string `json:"evidence"`
	Recommendation string `json:"recommendation"`
	Alternative    string `json:"alternative"`
}

// ReadDecision reads only the saved final answer of a completed, attributed
// assistant run in this workspace. Missing or unstructured answers are
// unavailable. It never starts work or contacts a model.
func (rt *Runtime) ReadDecision(ctx context.Context, runID string) (DecisionView, error) {
	view := DecisionView{Version: ReadVersion, RunID: runID}
	var answer string
	if err := rt.withHistory(ctx, func(s *history.Store, workspace string) error {
		var err error
		view.ConversationID, answer, err = s.AssistantFinalAnswer(ctx, workspace, runID, maxDecisionBytes)
		return err
	}); err != nil {
		return DecisionView{}, err
	}
	fields, ok := decisionFields(answer)
	if ok {
		view.Available = true
		view.Finding, view.Evidence, view.Recommendation, view.Alternative = fields[0], fields[1], fields[2], fields[3]
	}
	return view, nil
}

func decisionFields(answer string) ([4]string, bool) {
	var fields [4]string
	rest := answer
	for i, label := range [...]string{"Finding: ", "Evidence: ", "Recommendation: ", "Alternative: "} {
		line, next, hasLF := strings.Cut(rest, "\n")
		if hasLF {
			line = strings.TrimSuffix(line, "\r")
		}
		value, ok := strings.CutPrefix(line, label)
		if !ok || strings.TrimSpace(value) == "" || !utf8.ValidString(value) || strings.ContainsFunc(value, decisionLineBreakOrControl) {
			return [4]string{}, false
		}
		fields[i], rest = value, next
	}
	return fields, rest == ""
}

func decisionLineBreakOrControl(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

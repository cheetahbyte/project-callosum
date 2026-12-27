package inference

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

const (
	reportFeedbackName = "report_feedback"
	maxFeedbackBytes   = 2000
	feedbackRecorded   = "recorded"
	feedbackEphemeral  = "not recorded: ephemeral run"
)

// Feedback is a validated report_feedback call.
type Feedback struct {
	Kind       string `json:"kind"`
	Problem    string `json:"problem"`
	Workaround string `json:"workaround"`
	Suggestion string `json:"suggestion"`
}

var feedbackFields = []field{
	{name: "problem", required: true, nonEmpty: true, maxBytes: maxFeedbackBytes, desc: "What blocked the work, in your own words."},
	{name: "kind", enum: []string{"agent", "user"}, desc: "agent (default): you were blocked. user: you saw the user hit a roadblock."},
	{name: "workaround", maxBytes: maxFeedbackBytes, desc: "How you got around it, if you did."},
	{name: "suggestion", maxBytes: maxFeedbackBytes, desc: "What would prevent it."},
}

var reportFeedbackSpec = spec(reportFeedbackName, "Record a roadblock in the user's feedback journal, then continue working. "+
	"Use it when a tool, the environment or missing information blocked you, or when you saw the user blocked. "+
	"Never include secrets, prompts or file contents. It does not notify anyone, get help or retry anything.")

func withFeedback(tools toolset, call toolHandler, report func(context.Context, Feedback) (string, error)) (toolset, toolHandler) {
	if call == nil || report == nil {
		return tools, call
	}
	return extend(tools, reportFeedbackSpec), func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		if name != reportFeedbackName {
			return call(ctx, name, args)
		}
		f := Feedback{Kind: "agent"}
		if err := json.Unmarshal(args, &f); err != nil {
			return "", err
		}
		f.Problem, f.Workaround, f.Suggestion = strings.TrimSpace(f.Problem), strings.TrimSpace(f.Workaround), strings.TrimSpace(f.Suggestion)
		if f.Problem == "" {
			return "", errors.New(`invalid arguments: "problem" must not be empty`)
		}
		return report(ctx, f)
	}
}

func recordFeedback(record func(context.Context, Feedback) error) func(context.Context, Feedback) (string, error) {
	if record == nil {
		return nil
	}
	return func(ctx context.Context, f Feedback) (string, error) {
		if err := record(ctx, f); err != nil {
			return "", err
		}
		return feedbackRecorded, nil
	}
}

func discardFeedback(context.Context, Feedback) (string, error) { return feedbackEphemeral, nil }

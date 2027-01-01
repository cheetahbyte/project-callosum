// Package question implements the tool for asking the user a question.
package question

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
)

func init() { tools.Register(askTool{}) }

const noUser = "ask_user_question needs an interactive terminal; no user is present in axon ask. Ask the user in your reply instead."

type askTool struct{}

func (askTool) Exclusive() bool { return true }

func (askTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "ask_user_question",
		Description: "Ask sequentially with described options. Custom input is automatic; never label options Other, Type something., or Next. List recommendations first with (Recommended). Use multiSelect for multiple answers. Add a skippable finalQuestion only for extra context.",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "questions": {
      "type": "array",
      "minItems": 1,
      "maxItems": 4,
      "items": {
        "type": "object",
        "properties": {
          "question": {"type": "string", "minLength": 1},
          "header": {"type": "string", "minLength": 1, "maxLength": 16},
          "options": {
            "type": "array",
            "minItems": 2,
            "maxItems": 4,
            "items": {
              "type": "object",
              "properties": {
                "label": {"type": "string", "minLength": 1, "maxLength": 60},
                "description": {"type": "string", "minLength": 1}
              },
              "required": ["label", "description"]
            }
          },
          "multiSelect": {"type": "boolean"}
        },
        "required": ["question", "header", "options"]
      }
    },
    "finalQuestion": {"type": "string", "minLength": 1, "description": "Optional open-ended prompt asked after all questions. Ask for additional context, constraints, or notes. The user can leave it blank. Omit when unnecessary."}
  },
  "required": ["questions"]
}`),
	}
}

type option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type questionArg struct {
	Question    string   `json:"question"`
	Header      string   `json:"header"`
	Options     []option `json:"options"`
	MultiSelect bool     `json:"multiSelect"`
}

type params struct {
	Questions     []questionArg `json:"questions"`
	FinalQuestion *string       `json:"finalQuestion"`
}

type answer struct {
	QuestionIndex int      `json:"questionIndex"`
	Question      string   `json:"question"`
	Kind          string   `json:"kind"`
	Selected      []string `json:"selected"`
	Text          string   `json:"text,omitempty"`
	// Notes are what the user added to selected options, by option label.
	Notes map[string]string `json:"notes,omitempty"`
}

type additionalContext struct {
	Question string `json:"question"`
	Text     string `json:"text"`
}

type outcome struct {
	Cancelled         bool               `json:"cancelled"`
	Answers           []answer           `json:"answers"`
	AdditionalContext *additionalContext `json:"additionalContext,omitempty"`
}

func rangeError(name string, lo, hi int) string {
	return fmt.Sprintf("%s: %d to %d", name, lo, hi)
}

func validate(p params) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if n := len(p.Questions); n < 1 || n > 4 {
		return rangeError("questions", 1, 4)
	}
	for _, q := range p.Questions {
		if n := len(q.Options); n < 2 || n > 4 {
			return rangeError("options", 2, 4)
		}
		if n := len([]rune(q.Header)); n > 16 {
			return rangeError("header", 1, 16) + " characters"
		}
		for _, o := range q.Options {
			if n := len([]rune(o.Label)); n > 60 {
				return rangeError("label", 1, 60) + " characters"
			}
		}
	}
	seen := map[string]bool{}
	for _, q := range p.Questions {
		if strings.TrimSpace(q.Question) == "" || strings.TrimSpace(q.Header) == "" {
			return "Questions and headers cannot be blank."
		}
		key := strings.TrimSpace(q.Question)
		if seen[key] {
			return "Duplicate question."
		}
		seen[key] = true
		labels := map[string]bool{}
		for _, o := range q.Options {
			label := strings.ToLower(strings.TrimRight(strings.TrimSpace(o.Label), ".!"))
			if label == "" || strings.TrimSpace(o.Description) == "" {
				return "Options need a label and description."
			}
			switch label {
			case "other", "type something", "next":
				return "Other, Type something., and Next are reserved labels."
			}
			if labels[label] {
				return "Duplicate option label."
			}
			labels[label] = true
		}
	}
	if p.FinalQuestion != nil && strings.TrimSpace(*p.FinalQuestion) == "" {
		return "finalQuestion cannot be blank."
	}
	return ""
}

func (askTool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var p params
	if err := json.Unmarshal(raw, &p); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	if msg := validate(p); msg != "" {
		return core.ErrorResult(msg)
	}
	if env.User == nil {
		return core.ErrorResult(noUser)
	}
	if ctx.Err() != nil {
		return core.ErrorResult("Operation aborted")
	}
	prompts := make([]core.Prompt, 0, len(p.Questions)+1)
	for i, q := range p.Questions {
		prompt := core.Prompt{Header: q.Header, Question: q.Question, Multi: q.MultiSelect, Back: i > 0}
		for _, o := range q.Options {
			prompt.Choices = append(prompt.Choices, core.Choice{Label: o.Label, Description: o.Description})
		}
		prompts = append(prompts, prompt)
	}
	if p.FinalQuestion != nil {
		prompts = append(prompts, core.Prompt{Header: "Notes", Question: *p.FinalQuestion, Back: true})
	}
	// Each step can go back to the one before; a step shows what was picked,
	// typed and noted in it before, and keeps it unless the user changes it.
	replies := make([]*core.Reply, len(prompts))
	for i := 0; i < len(prompts); {
		prompt := prompts[i]
		prompt.Prev = replies[i]
		if len(prompts) > 1 {
			prompt.Step, prompt.Steps = i+1, len(prompts)
		}
		reply, err := env.User.Ask(ctx, prompt)
		if errors.Is(err, core.ErrBack) && i > 0 {
			// The reply is what the user had picked, typed and noted, kept
			// for when they come back; it need not make an answer.
			replies[i] = &reply
			i--
			continue
		}
		if err != nil {
			return fail(ctx, err)
		}
		replies[i] = &reply
		i++
	}
	res := outcome{Answers: []answer{}}
	for i, q := range p.Questions {
		reply := *replies[i]
		a := answer{QuestionIndex: i, Question: q.Question, Selected: []string{}}
		if text := strings.TrimSpace(reply.Text); text != "" {
			a.Kind, a.Text = "custom", text
		} else {
			a.Kind = "option"
			if q.MultiSelect {
				a.Kind = "multi"
			}
			for _, idx := range reply.Selected {
				if idx >= 0 && idx < len(q.Options) {
					label := q.Options[idx].Label
					a.Selected = append(a.Selected, label)
					if note := strings.TrimSpace(reply.Notes[idx]); note != "" {
						if a.Notes == nil {
							a.Notes = map[string]string{}
						}
						a.Notes[label] = note
					}
				}
			}
		}
		res.Answers = append(res.Answers, a)
	}
	if p.FinalQuestion != nil {
		if text := strings.TrimSpace(replies[len(replies)-1].Text); text != "" {
			res.AdditionalContext = &additionalContext{Question: *p.FinalQuestion, Text: text}
		}
	}
	return encode(res)
}

func fail(ctx context.Context, err error) core.ToolResult {
	if errors.Is(err, core.ErrDismissed) {
		return encode(outcome{Cancelled: true, Answers: []answer{}})
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return core.ErrorResult("Operation aborted")
	}
	return core.ErrorResult(err.Error())
}

func encode(o outcome) core.ToolResult {
	data, err := json.Marshal(o)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	return core.TextResult(string(data))
}

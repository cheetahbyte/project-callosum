package inference

import (
	"context"
	"strings"
	"unicode"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// MaxContextBytes caps the text a conversation request may carry: the
// prompts and answers of included earlier turns plus the new prompt. It is a
// conservative stand-in for the model's context window, which Callosum does
// not know. Run is not subject to it.
const MaxContextBytes = 256 << 10

const maxRunIDLen = 128

// Turn is one earlier exchange of a conversation as recorded by the caller.
// Outcome holds a recorded Outcome value such as "completed".
type Turn struct {
	Prompt, Answer, Outcome string
}

// Validate checks cfg, prompt and the context deadline as RunConversation
// does before it knows the earlier turns, without contacting Soma. Use it to
// reject a request before admitting it to durable history. Errors are
// *InputError values.
func Validate(ctx context.Context, cfg Config, prompt string) error {
	if err := validate(ctx, cfg, prompt); err != nil {
		return err
	}
	if len(prompt) > MaxContextBytes {
		return &InputError{Field: "prompt", Message: "the prompt exceeds Callosum's context limit; shorten it"}
	}
	return nil
}

// RunConversation sends prompt as a text-only follow-up after the completed
// earlier turns in prior, in order, under the caller-supplied runID. Turns
// whose Outcome is not "completed" are left out entirely; no tool calls or
// results are sent and no tools are offered. It fails before any request
// with FailLimit when the included context exceeds MaxContextBytes, and with
// an *InputError like Run for invalid input, an invalid runID ("run") or a
// completed turn without a prompt or answer ("history"). Otherwise it
// behaves like Run.
func RunConversation(ctx context.Context, cfg Config, runID string, prior []Turn, prompt string, obs Observer) (Result, error) {
	if err := Validate(ctx, cfg, prompt); err != nil {
		return Result{}, err
	}
	if runID == "" || len(runID) > maxRunIDLen || strings.IndexFunc(runID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return Result{}, &InputError{Field: "run", Message: "the run ID is missing or malformed"}
	}
	var msgs []soma.Message
	size := len(prompt)
	for _, t := range prior {
		if t.Outcome != string(OutcomeCompleted) {
			continue
		}
		if strings.TrimSpace(t.Prompt) == "" || strings.TrimSpace(t.Answer) == "" {
			return Result{}, &InputError{Field: "history", Message: "a completed earlier turn has no prompt or answer"}
		}
		size += len(t.Prompt) + len(t.Answer)
		msgs = append(msgs, userMessage(t.Prompt), assistantMessage(t.Answer))
	}
	msgs = append(msgs, userMessage(prompt))
	return runText(ctx, cfg, runID, msgs, size, obs)
}

func assistantMessage(text string) soma.Message {
	return soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{{Type: soma.BlockText, Text: text}}}
}

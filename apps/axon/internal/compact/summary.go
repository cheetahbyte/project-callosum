package compact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

// SystemPrompt instructs the model to summarize rather than continue the
// conversation. It and the two summarization prompts are Pi's
// texts (pi-coding-agent dist/core/compaction/utils.js, compaction.js).
const SystemPrompt = `You are a context summarization assistant. Your task is to read a conversation between a user and an AI assistant, then produce a structured summary following the exact format specified.

Do NOT continue the conversation. Do NOT respond to any questions in the conversation. ONLY output the structured summary.`

// SummarizationPrompt asks for an initial structured conversation summary.
const SummarizationPrompt = `The messages above are a conversation to summarize. Create a structured context checkpoint summary that another LLM will use to continue the work.

Use this EXACT format:

## Goal
[What is the user trying to accomplish? Can be multiple items if the session covers different tasks.]

## Constraints & Preferences
- [Any constraints, preferences, or requirements mentioned by user]
- [Or "(none)" if none were mentioned]

## Progress
### Done
- [x] [Completed tasks/changes]

### In Progress
- [ ] [Current work]

### Blocked
- [Issues preventing progress, if any]

## Key Decisions
- **[Decision]**: [Brief rationale]

## Failed Attempts & Ruled-Out Approaches
- [What was tried and failed, why it failed, or hypotheses ruled out — or "(none)"]

## Next Steps
1. [Ordered list of what should happen next]

## Critical Context
- [Any data, examples, or references needed to continue]
- [Or "(none)" if not applicable]

Keep each section concise. Preserve exact file paths, function names, and error messages.`

const updateSummarizationInstructions = `Update the existing structured summary with new information. RULES:
- PRESERVE all existing information from the previous summary
- ADD new progress, decisions, and context from the new messages
- UPDATE the Progress section: move items from "In Progress" to "Done" when completed
- UPDATE "Next Steps" based on what was accomplished
- PRESERVE exact file paths, function names, and error messages
- If something is no longer relevant, you may remove it

Use this EXACT format:

## Goal
[Preserve existing goals, add new ones if the task expanded]

## Constraints & Preferences
- [Preserve existing, add new ones discovered]

## Progress
### Done
- [x] [Include previously done items AND newly completed items]

### In Progress
- [ ] [Current work - update based on progress]

### Blocked
- [Current blockers - remove if resolved]

## Key Decisions
- **[Decision]**: [Brief rationale] (preserve all previous, add new)

## Failed Attempts & Ruled-Out Approaches
- [Preserve previous failed attempts still relevant, add new dead ends / ruled-out hypotheses]

## Next Steps
1. [Update based on current state]

## Critical Context
- [Preserve important context, add new if needed]

Keep each section concise. Preserve exact file paths, function names, and error messages.`

// UpdateSummarizationPrompt asks for new messages to be incorporated into an existing summary.
const UpdateSummarizationPrompt = `The messages above are NEW conversation messages to incorporate into the existing summary provided in <previous-summary> tags.

` + updateSummarizationInstructions

// toolResultMaxChars bounds each tool result in the serialized conversation.
const (
	toolResultMaxChars = 2000
	toolArgMaxChars    = 1000
)

// Serialize writes messages as the text the summary request carries;
// thinking is left out and tool errors are explicitly marked.
func Serialize(msgs []core.Message) string {
	return strings.Join(serializeParts(msgs), "\n\n")
}

// SerializeBudgeted writes messages like Serialize, dropping the oldest
// serialized entries when the total exceeds maxChars (if maxChars > 0) so
// the summarization request itself cannot overflow the model's context window.
func SerializeBudgeted(msgs []core.Message, maxChars int) string {
	parts := serializeParts(msgs)
	if maxChars <= 0 {
		return strings.Join(parts, "\n\n")
	}
	total := 0
	for i, p := range parts {
		total += len(p)
		if i > 0 {
			total += 2
		}
	}
	if total <= maxChars {
		return strings.Join(parts, "\n\n")
	}
	// Keep the most recent serialized entries that fit inside maxChars.
	kept := 0
	used := 0
	for i := len(parts) - 1; i >= 0; i-- {
		add := len(parts[i])
		if kept > 0 {
			add += 2
		}
		if used+add > maxChars && kept > 0 {
			break
		}
		used += add
		kept++
	}
	omitted := len(parts) - kept
	tail := strings.Join(parts[omitted:], "\n\n")
	if omitted == 0 {
		return truncateChars(tail, maxChars)
	}
	return fmt.Sprintf("[%d older message parts omitted to fit summarization budget]\n\n%s", omitted, tail)
}

func serializeParts(msgs []core.Message) []string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var parts []string
	for _, m := range msgs {
		switch m.Role {
		case core.RoleUser:
			if t := m.Text(); t != "" {
				parts = append(parts, "[User]: "+t)
			}
		case core.RoleAssistant:
			var texts, calls []string
			hasText := false
			for _, b := range m.Blocks {
				switch b.Type {
				case core.BlockText:
					hasText = true
					texts = append(texts, b.Text)
				case core.BlockToolCall:
					calls = append(calls, b.Name+"("+callArgs(b.Args)+")")
				case core.BlockThinking, core.BlockImage:
					// Images and thinking are not summarized.
				}
			}
			if hasText {
				parts = append(parts, "[Assistant]: "+strings.Join(texts, "\n"))
			}
			if len(calls) > 0 {
				parts = append(parts, "[Assistant tool calls]: "+strings.Join(calls, "; "))
			}
		case core.RoleTool:
			if t := m.Text(); t != "" {
				prefix := "[Tool result]: "
				if m.IsError {
					prefix = "[Tool error]: "
				}
				parts = append(parts, prefix+truncateChars(t, toolResultMaxChars))
			}
		}
	}
	return parts
}

// callArgs writes a call's arguments as k=<JSON>, in the order the model
// wrote them; arguments that are not an object give nothing, as in Pi.
func callArgs(raw json.RawMessage) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return ""
	}
	var parts []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		key, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			break
		}
		var compact bytes.Buffer
		if json.Compact(&compact, v) != nil {
			break
		}
		parts = append(parts, key+"="+truncateChars(compact.String(), toolArgMaxChars))
	}
	return strings.Join(parts, ", ")
}

func truncateChars(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf("\n\n[... %d more characters truncated]", len(r)-n)
}

// FileLists returns the paths of read, write, and edit calls in msgs,
// merged with the previous compaction's lists: modified is written or
// edited, read is read and not modified, both sorted.
func FileLists(msgs []core.Message, prevRead, prevModified []string) (read, modified []string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	reads, mods := map[string]bool{}, map[string]bool{}
	for _, p := range prevRead {
		reads[p] = true
	}
	for _, p := range prevModified {
		mods[p] = true
	}
	failedCalls := map[string]bool{}
	for _, m := range msgs {
		if m.Role == core.RoleTool && m.IsError && m.CallID != "" {
			failedCalls[m.CallID] = true
		}
	}
	for _, m := range msgs {
		if m.Role != core.RoleAssistant {
			continue
		}
		for _, b := range m.Blocks {
			if b.Type != core.BlockToolCall {
				continue
			}
			if b.CallID != "" && failedCalls[b.CallID] {
				continue
			}
			var args struct {
				Path json.RawMessage `json:"path"`
			}
			var path string
			if json.Unmarshal(b.Args, &args) != nil || json.Unmarshal(args.Path, &path) != nil || path == "" {
				continue
			}
			switch b.Name {
			case "image", "read":
				reads[path] = true
			case "write", "edit":
				mods[path] = true
			}
		}
	}
	for p := range mods {
		modified = append(modified, p)
	}
	for p := range reads {
		if !mods[p] {
			read = append(read, p)
		}
	}
	sort.Strings(read)
	sort.Strings(modified)
	return read, modified
}

// fileSections is what follows the summary text: the lists as XML tags,
// an empty list left out.
func fileSections(read, modified []string) string {
	var sections []string
	if len(read) > 0 {
		sections = append(sections, "<read-files>\n"+strings.Join(read, "\n")+"\n</read-files>")
	}
	if len(modified) > 0 {
		sections = append(sections, "<modified-files>\n"+strings.Join(modified, "\n")+"\n</modified-files>")
	}
	if len(sections) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(sections, "\n\n")
}

// summaryPrompt is the one user message of the summary request.
func summaryPrompt(msgs []core.Message, previous, instructions string, maxChars int) string {
	var b strings.Builder
	b.WriteString("<conversation>\n")
	b.WriteString(SerializeBudgeted(msgs, maxChars))
	b.WriteString("\n</conversation>\n\n")
	base := SummarizationPrompt
	if previous != "" {
		b.WriteString("<previous-summary>\n" + previous + "\n</previous-summary>\n\n")
		base = UpdateSummarizationPrompt
	}
	if instructions != "" {
		base += "\n\nAdditional focus: " + instructions
	}
	b.WriteString(base)
	return b.String()
}

// summaryText checks the summary reply as Pi's generateSummary does and
// returns its text.
func summaryText(reply core.Message) (string, error) {
	switch reply.StopReason {
	case core.StopLength:
		return "", errors.New("summarization failed: generation hit the token cap and the summary is incomplete")
	case core.StopAborted, core.StopError:
		return "", fmt.Errorf("summarization failed: the reply ended with %s", reply.StopReason)
	case core.StopEnd, core.StopToolCalls:
		// Normal stops continue to the text check.
	}
	var texts []string
	for _, b := range reply.Blocks {
		switch b.Type {
		case core.BlockToolCall:
			return "", errors.New("summarization attempted to call a tool")
		case core.BlockText:
			texts = append(texts, b.Text)
		case core.BlockThinking, core.BlockImage:
			// Thinking and image blocks are not part of the summary text.
		}
	}
	text := strings.Join(texts, "\n")
	if strings.TrimSpace(text) == "" {
		return "", errors.New("summarization returned no text")
	}
	return text, nil
}

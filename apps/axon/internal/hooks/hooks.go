// Package hooks runs the commands configured in hooks.json, in Claude Code's
// format, at the agent's hook points.
package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/core"
)

const (
	defaultTimeout    = 600 * time.Second
	promptTimeout     = 30 * time.Second
	sessionEndTimeout = 1500 * time.Millisecond
)

// events are the hook events axon fires; others in hooks.json are ignored.
var events = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "Stop", "PreCompact", "SessionEnd"}

// Options configures the hook runner and supplies its session metadata.
type Options struct {
	Root           string
	Cwd            string
	SessionID      string
	TranscriptPath string
	Notify         func(text string) // warnings for the user; may be nil
}

type handler struct {
	Type    string   `json:"type"`
	Command *string  `json:"command"`
	Args    []string `json:"args"`
	Timeout *float64 `json:"timeout"`
	If      string   `json:"if"`
}

type group struct {
	Matcher string    `json:"matcher"`
	Hooks   []handler `json:"hooks"`
}

// Runner dispatches configured hooks for session and tool events.
type Runner struct {
	o      Options
	groups map[string][]group
}

// Load reads <Root>/hooks.json. A missing file gives a runner with no hooks.
func Load(o Options) (*Runner, error) {
	path := filepath.Join(o.Root, "hooks.json")
	r := &Runner{o: o, groups: map[string][]group{}}
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("hooks are off: %w", err)
	}
	var file struct {
		Hooks           map[string]json.RawMessage `json:"hooks"`
		DisableAllHooks bool                       `json:"disableAllHooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("hooks are off: %s: %w", path, err)
	}
	if file.DisableAllHooks {
		return r, nil
	}
	for _, event := range events {
		raw, ok := file.Hooks[event]
		if !ok {
			continue
		}
		var groups []group
		if err := json.Unmarshal(raw, &groups); err != nil {
			return nil, fmt.Errorf("hooks are off: %s: %s: %w", path, event, err)
		}
		r.groups[event] = groups
	}
	return r, nil
}

// fire runs the handlers of event whose group matches one of subjects (all
// groups when subjects is empty), concurrently, and merges their outcomes.
func (r *Runner) fire(ctx context.Context, event string, subjects []string, extra map[string]any, timeout time.Duration) Outcome { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var merged Outcome
	if r == nil {
		return merged
	}
	cwd := r.cwd(ctx)
	toolName, _ := extra["tool_name"].(string)
	toolInput, _ := extra["tool_input"].(map[string]any)
	seen := map[string]bool{}
	var selected []handler
	for _, g := range r.groups[event] {
		if len(subjects) > 0 && !matchesAny(g.Matcher, subjects) {
			continue
		}
		for _, h := range g.Hooks {
			if h.Type != "command" || h.Command == nil {
				continue
			}
			key, _ := json.Marshal([]any{*h.Command, h.Args})
			if seen[string(key)] {
				continue
			}
			if h.If != "" && (toolInput == nil || !MatchIf(h.If, toolName, toolInput, cwd)) {
				continue
			}
			seen[string(key)] = true
			selected = append(selected, h)
		}
	}
	if len(selected) == 0 {
		return merged
	}

	payload := map[string]any{
		"session_id":      r.o.SessionID,
		"transcript_path": r.o.TranscriptPath,
		"cwd":             cwd,
		"permission_mode": "default",
		"hook_event_name": event,
	}
	for k, v := range extra {
		payload[k] = v
	}
	input, err := json.Marshal(payload)
	if err != nil {
		r.notify(fmt.Sprintf("%s hooks not run: %v", event, err))
		return merged
	}

	outcomes := make([]Outcome, len(selected))
	var wg sync.WaitGroup
	for i, h := range selected {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := timeout
			if h.Timeout != nil && *h.Timeout > 0 {
				t = time.Duration(*h.Timeout * float64(time.Second))
			}
			out := execute(ctx, h, cwd, r.o.Cwd, input, t)
			outcomes[i] = Interpret(event, out.stdout, out.stderr, out.code)
		}()
	}
	wg.Wait()

	for _, o := range outcomes {
		merged.Context = append(merged.Context, o.Context...)
		merged.Notices = append(merged.Notices, o.Notices...)
		merged.Block = firstNonEmpty(merged.Block, o.Block)
		merged.Ask = firstNonEmpty(merged.Ask, o.Ask)
		merged.Stop = firstNonEmpty(merged.Stop, o.Stop)
		if o.UpdatedInput != nil {
			merged.UpdatedInput = o.UpdatedInput
		}
	}
	for _, n := range merged.Notices {
		r.notify(n)
	}
	return merged
}

func matchesAny(matcher string, subjects []string) bool {
	for _, s := range subjects {
		if Match(matcher, s) {
			return true
		}
	}
	return false
}

func (r *Runner) cwd(ctx context.Context) string {
	if dir := core.Cwd(ctx); dir != "" {
		return dir
	}
	return r.o.Cwd
}

func (r *Runner) notify(text string) {
	if r.o.Notify != nil {
		r.o.Notify(text)
	}
}

// SessionStart fires the session-start hooks and returns any additional context.
func (r *Runner) SessionStart(ctx context.Context, source, model string) []string {
	return r.fire(ctx, "SessionStart", []string{source}, map[string]any{"source": source, "model": model}, defaultTimeout).Context
}

// SessionEnd notifies hooks that the session has ended.
func (r *Runner) SessionEnd(ctx context.Context, reason string) {
	r.fire(ctx, "SessionEnd", []string{reason}, map[string]any{"reason": reason}, sessionEndTimeout)
}

// PreCompact notifies PreCompact hooks; their outcome is ignored but for
// notices. trigger is "auto" or "manual"; instructions "" is sent as null.
func (r *Runner) PreCompact(ctx context.Context, trigger, instructions string) {
	var custom any
	if instructions != "" {
		custom = instructions
	}
	r.fire(ctx, "PreCompact", []string{trigger}, map[string]any{"trigger": trigger, "custom_instructions": custom}, defaultTimeout)
}

// UserPromptSubmit fires the prompt hooks and returns a blocking reason or additional context.
func (r *Runner) UserPromptSubmit(ctx context.Context, prompt string) (block string, context []string) {
	o := r.fire(ctx, "UserPromptSubmit", nil, map[string]any{"prompt": prompt}, promptTimeout)
	if b := firstNonEmpty(o.Block, o.Stop); b != "" {
		return b, nil
	}
	return "", o.Context
}

// PreToolUse runs hooks for a proposed tool call and returns their decision.
func (r *Runner) PreToolUse(ctx context.Context, call core.Block, args json.RawMessage) agent.ToolDecision {
	return r.preToolUse(ctx, call, args, nil)
}

func (r *Runner) preToolUse(ctx context.Context, call core.Block, args json.RawMessage, added map[string]any) agent.ToolDecision {
	subjects, extra := r.toolEvent(ctx, call, args, added)
	o := r.fire(ctx, "PreToolUse", subjects, extra, defaultTimeout)
	switch {
	case o.Stop != "":
		return agent.ToolDecision{Block: o.Stop, Stop: o.Stop}
	case o.Block != "":
		return agent.ToolDecision{Block: o.Block}
	case o.Ask != "":
		return agent.ToolDecision{Block: "Not approved: " + o.Ask}
	}
	d := agent.ToolDecision{Context: o.Context}
	if o.UpdatedInput != nil {
		updated, err := FromClaude(call.Name, args, r.cwd(ctx), o.UpdatedInput)
		if err != nil {
			r.notify(fmt.Sprintf("PreToolUse hook returned unusable updatedInput: %v", err))
		} else {
			d.Args = updated
		}
	}
	return d
}

// PostToolUse fires PostToolUse for a result that succeeded and
// PostToolUseFailure for an error result.
func (r *Runner) PostToolUse(ctx context.Context, call core.Block, args json.RawMessage, result core.ToolResult) agent.ToolDecision {
	return r.postToolUse(ctx, call, args, result, nil)
}

func (r *Runner) postToolUse(ctx context.Context, call core.Block, args json.RawMessage, result core.ToolResult, added map[string]any) agent.ToolDecision {
	subjects, extra := r.toolEvent(ctx, call, args, added)
	event := "PostToolUse"
	if result.IsError {
		event = "PostToolUseFailure"
		var texts []string
		for _, b := range result.Blocks {
			if b.Type == core.BlockText {
				texts = append(texts, b.Text)
			}
		}
		extra["error"] = strings.Join(texts, "\n")
	} else {
		content := []map[string]any{}
		for _, b := range result.Blocks {
			if b.Type == core.BlockText {
				content = append(content, map[string]any{"type": "text", "text": b.Text})
			}
		}
		extra["tool_response"] = map[string]any{"content": content}
	}
	o := r.fire(ctx, event, subjects, extra, defaultTimeout)
	return agent.ToolDecision{Block: o.Block, Context: o.Context, Stop: o.Stop}
}

// Stop runs the stop hooks and returns any feedback asking the agent to continue.
func (r *Runner) Stop(ctx context.Context, lastText string, active bool) (reason string) {
	o := r.fire(ctx, "Stop", nil, map[string]any{"stop_hook_active": active, "last_assistant_message": lastText}, defaultTimeout)
	if o.Stop != "" {
		return ""
	}
	var feedback []string
	if o.Block != "" {
		feedback = append(feedback, o.Block)
	}
	return strings.Join(append(feedback, o.Context...), "\n\n")
}

// toolEvent builds the subjects and input fields of a tool event; added
// fields, such as a subagent's agent_id, go into the input too.
func (r *Runner) toolEvent(ctx context.Context, call core.Block, args json.RawMessage, added map[string]any) ([]string, map[string]any) {
	name, input := ToClaude(call.Name, args, r.cwd(ctx))
	extra := map[string]any{"tool_name": name, "tool_input": input, "tool_use_id": call.CallID}
	for k, v := range added {
		extra[k] = v
	}
	if parent := core.Parent(ctx); parent != "" {
		extra["parent_tool_use_id"] = parent
	}
	return []string{name, call.Name}, extra
}

var _ agent.Hooks = (*Runner)(nil)

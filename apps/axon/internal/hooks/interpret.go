package hooks

import (
	"encoding/json"
	"fmt"
	"strings"
)

const maxContext = 10_000

// Outcome is what one handler, or all handlers of an event, decided.
type Outcome struct {
	Context      []string
	Notices      []string
	Block        string
	Ask          string
	Stop         string
	UpdatedInput map[string]any
}

// fields is decoded JSON of unknown shape; a field of the wrong type counts as absent.
type fields map[string]any

func (f fields) str(key string) (string, bool) {
	s, ok := f[key].(string)
	return s, ok
}

func (f fields) obj(key string) fields {
	m, _ := f[key].(map[string]any)
	return m
}

var plainTextEvents = map[string]bool{"SessionStart": true, "UserPromptSubmit": true}

var legacyDecisions = map[string]string{"block": "deny", "approve": "allow"}

// Interpret reads one handler's result. exitCode -1 means timed out, failed to start, or was cancelled.
func Interpret(event, stdout, stderr string, exitCode int) Outcome { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var o Outcome
	if exitCode < 0 {
		return o
	}
	stdout, stderr = strings.TrimSpace(stdout), strings.TrimSpace(stderr)

	var out fields
	parsed := false
	if strings.HasPrefix(stdout, "{") && strings.HasSuffix(stdout, "}") {
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			out = nil
			o.Notices = append(o.Notices, event+" hook printed invalid JSON")
		} else {
			parsed = true
		}
	} else if exitCode == 0 && stdout != "" && plainTextEvents[event] {
		o.Context = append(o.Context, capContext(stdout))
	}
	if !parsed && exitCode != 0 && exitCode != 2 {
		first, _, _ := strings.Cut(stderr, "\n")
		o.Notices = append(o.Notices, fmt.Sprintf("%s hook failed with status %d: %s", event, exitCode, first))
	}

	specific := out.obj("hookSpecificOutput")
	var decision string
	if event == "PreToolUse" {
		if d, ok := specific.str("permissionDecision"); ok {
			decision = d
		} else if d, ok := out.str("decision"); ok {
			decision = legacyDecisions[d]
		}
	} else if d, _ := out.str("decision"); d == "block" {
		decision = "deny"
	}
	reason, ok := specific.str("permissionDecisionReason")
	if !ok {
		reason, _ = out.str("reason")
	}
	switch {
	case decision == "deny":
		o.Block = firstNonEmpty(reason, stderr, "Blocked by hook")
	case exitCode == 2:
		o.Block = firstNonEmpty(stderr, "Blocked by hook")
	case decision == "ask":
		o.Ask = firstNonEmpty(reason, "A hook asks you to confirm this tool call")
	}

	if s, _ := specific.str("additionalContext"); s != "" {
		o.Context = append(o.Context, capContext(s))
	}
	if u := specific.obj("updatedInput"); u != nil {
		o.UpdatedInput = u
	}
	if c, ok := out["continue"].(bool); ok && !c {
		stopReason, _ := out.str("stopReason")
		o.Stop = firstNonEmpty(stopReason, "Stopped by hook")
	}
	if m, _ := out.str("systemMessage"); m != "" {
		o.Notices = append(o.Notices, m)
	}
	return o
}

func capContext(s string) string {
	r := []rune(s)
	if len(r) <= maxContext {
		return s
	}
	return string(r[:maxContext]) + fmt.Sprintf("\n[Hook output truncated at %d characters]", maxContext)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

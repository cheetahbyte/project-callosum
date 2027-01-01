package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

// Descriptions and texts follow the owner's subagent packages,
// @tintinweb/pi-subagents (Agent, get_subagent_result, steer_subagent) and
// @cheetahbyte/pi-subagents (ask_parent, answer_subagent_question).

type agentTool struct {
	m    *Manager
	spec core.ToolSpec
}

func (t agentTool) Spec() core.ToolSpec { return t.spec }

func (t agentTool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a spawnArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	return t.m.spawn(ctx, a, env.Cwd)
}

func (m *Manager) agentSpec() core.ToolSpec {
	var types []string
	for _, d := range m.Enabled() {
		types = append(types, "- "+d.Name+": "+d.Description+" (Tools: "+m.toolsSummary(d)+")")
	}
	description := `Delegate open-ended work or follow an agent's trigger. For known paths or symbols use bash, grep or find.
` + strings.Join(types, "\n") + `
No conversation shared. Give goal, context, constraints, report length and precise edits or a research question (not steps).
Batch independent calls in one message. Verify changes and summarize private results. On turn limit, check edits before using the supplied resume call.`

	background := "Omit or set false. Workers block and cannot delegate."
	capability := ""
	if m.owner == nil {
		description += `
Background by default. Do independent work. If blocked on a result, end with a brief pending update, not a final verdict. Resume on notification; never poll or sleep. Use steer_subagent for running agents.
Enable can_delegate when assigning a coordinating lead. Give outcome, constraints and worker model preferences.`
		background = "True: ID and completion notice. False only if blocked."
		capability = `"can_delegate": {"type": "boolean", "default": false, "description": "One level of foreground workers. Ignored on resume."},`
	}
	modelDescription, _ := json.Marshal(modelParamDescription(m.o.Config.ModelRefs()))
	schema := `{
  "type": "object",
  "properties": {
    ` + capability + `
    "prompt": {"type": "string"},
    "description": {"type": "string", "description": "UI label, 3-5 words."},
    "subagent_type": {"type": "string", "description": "Agent name listed above."},
    "model": {"type": "string", "description": ` + string(modelDescription) + `},
    "thinking": {"type": "string", "description": "Override: off, minimal, low, medium, high, xhigh."},
    "max_turns": {"type": "number", "minimum": 1, "description": "Pause after N replies. Default unlimited."},
    "run_in_background": {"type": "boolean", "description": "` + background + `"},
    "resume": {"type": "string", "description": "Finished or paused ID. Keeps context, resets turn budget."}
  },
  "required": ["prompt", "description", "subagent_type"]
}`
	return core.ToolSpec{Name: "Agent", Description: description, Schema: json.RawMessage(schema)}
}

// maxListedModels is the most models the Agent tool's description names;
// past it, the description points at the error that lists them.
const maxListedModels = 8

func modelParamDescription(refs []string) string {
	d := `Override: provider/modelId, unique substring or unambiguous family (latest numeric version).`
	switch {
	case len(refs) == 0:
		return d
	case len(refs) > maxListedModels:
		return d + fmt.Sprintf(" %d models. Ask user if ambiguous.", len(refs))
	}
	return d + " Available: " + strings.Join(refs, ", ") + "."
}

type resultTool struct{ m *Manager }

func (resultTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "get_subagent_result",
		Description: "Check status and retrieve a background agent's full result — its completion notification carries only a preview. Returns at once; to wait for a running agent, end your turn and its notification wakes you. Use the agent ID returned by Agent.",
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"agent_id":{"type":"string","description":"The agent ID to check."}},` +
			`"required":["agent_id"]}`),
	}
}

func (t resultTool) Run(_ context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		ID string `json:"agent_id"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	return t.m.result(a.ID)
}

func (m *Manager) result(id string) core.ToolResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.children[id]
	if c == nil {
		return core.ErrorResult(`Agent not found: "` + id + `". It may have been cleaned up.`)
	}
	v := c.view()
	c.claim()
	return core.TextResult(formatResult(v, ""))
}

// formatResult is get_subagent_result's text; final is the result when the
// caller already holds it.
func formatResult(v view, final string) string {
	stats := []string{fmt.Sprintf("Tool uses: %d", v.toolUses)}
	if t := formatTokens(v.usage); t != "" {
		stats = append(stats, t)
	}
	duration := formatDuration(v)
	if live(v.status) {
		duration += " (running)"
	}
	stats = append(stats, "Duration: "+duration)
	out := "Agent: " + v.id + "\n" +
		"Type: " + v.display + " | Status: " + string(v.status) + statusNote(v.status) + " | " + strings.Join(stats, " | ") + "\n" +
		"Description: " + v.description + "\n\n"
	switch {
	case v.question != nil:
		out += "Agent is waiting for your answer to a question.\n\n" +
			"Question ID: " + v.question.id + "\n" +
			"Question: " + v.question.text + "\n\n" +
			`Answer with the answer_subagent_question tool — question_id "` + v.question.id + `", answer "<your answer>".`
	case live(v.status):
		out += "Agent is still running. If blocked, end the turn with a pending update. Its notification will wake you."
	default:
		if final == "" && !v.noOutput {
			final = readFinal(v.path)
		}
		if v.status == statusError {
			out += "Error: " + v.err + partialSuffix(final)
		} else {
			out += orNoOutput(final) + pauseSuffix(v.pause)
		}
	}
	return out
}

type steerTool struct{ m *Manager }

func (steerTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name: "steer_subagent",
		Description: "Send a steering message to a running agent. The message will interrupt the agent after its current tool execution " +
			"and be injected into its conversation, allowing you to redirect its work mid-run. Only works on running agents.",
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"agent_id":{"type":"string","description":"The agent ID to steer (must be currently running)."},` +
			`"message":{"type":"string","description":"The steering message to send. This will appear as a user message in the agent's conversation."}},` +
			`"required":["agent_id","message"]}`),
	}
}

func (t steerTool) Run(_ context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		ID      string `json:"agent_id"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	m := t.m
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.children[a.ID]
	if c == nil {
		return core.ErrorResult(`Agent not found: "` + a.ID + `". It may have been cleaned up.`)
	}
	if !live(c.status) || c.agent == nil {
		return core.ErrorResult(`Agent "` + a.ID + `" is not running (status: ` + string(c.status) + `). Cannot steer a non-running agent.`)
	}
	c.agent.Steer(a.Message)
	var state []string
	if tokens := formatTokens(c.usageNow()); tokens != "" {
		state = append(state, tokens)
	}
	uses := "uses"
	if c.toolUses == 1 {
		uses = "use"
	}
	state = append(state, fmt.Sprintf("%d tool %s", c.toolUses, uses))
	return core.TextResult("Steering message sent to agent " + c.id + ". The agent will process it after its current tool execution.\n" +
		"Current state: " + strings.Join(state, " · "))
}

type answerTool struct{ m *Manager }

func (answerTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name: "answer_subagent_question",
		Description: "Answer a question a child agent asked you. The question_id identifies " +
			"the pending question; your answer resolves the child's ask_parent call.",
		Schema: json.RawMessage(`{"type":"object","properties":{"question_id":{"type":"string"},"answer":{"type":"string"}},"required":["question_id","answer"]}`),
	}
}

func (t answerTool) Run(_ context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		ID     string `json:"question_id"`
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	m := t.m
	m.mu.Lock()
	defer m.mu.Unlock()
	q := m.questions[a.ID]
	if q == nil {
		if m.settled[a.ID] {
			return core.ErrorResult(`Question "` + a.ID + `" is already settled`)
		}
		return core.ErrorResult(`No pending question: "` + a.ID + `"`)
	}
	m.settleLocked(a.ID, q, reply{text: a.Answer})
	return core.TextResult("Answer delivered to the subagent.")
}

// askParentTool is a child's ask_parent, bound to that child.
type askParentTool struct {
	m *Manager
	c *child
}

func (askParentTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name: "ask_parent",
		Description: "Ask the agent that spawned you a question and wait for its answer. " +
			"Use when only your parent can decide or provide information. You are " +
			"blocked until it answers, so prefer deciding on your own when possible.",
		Schema: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string"}},"required":["question"]}`),
	}
}

func (askParentTool) Exclusive() bool { return true }

func (t askParentTool) Run(ctx context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		Question string `json:"question"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	return t.m.ask(ctx, t.c, a.Question)
}

type stopTool struct{ m *Manager }

func (stopTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "stop_subagent",
		Description: "Cancel a running or queued background subagent.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"agent_id":{"type":"string","description":"The agent ID to stop"}},"required":["agent_id"]}`),
	}
}

func (t stopTool) Run(_ context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		ID string `json:"agent_id"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	if t.m.Stop(a.ID) {
		return core.TextResult("Stopped subagent " + a.ID + ".")
	}
	return core.ErrorResult(`No running or queued subagent with ID "` + a.ID + `".`)
}

const notificationMaxRunes = 8000

// notification is the <task-notification> the parent gets when a
// background child ends; the caller holds the mutex.
func (m *Manager) notification(c view, final string) string {
	preview := "No output."
	switch {
	case c.status == statusPaused:
		preview = orNoOutput(final) + pauseSuffix(c.pause)
	case final != "":
		preview = final
		if r := []rune(final); len(r) > notificationMaxRunes {
			preview = string(r[:notificationMaxRunes]) + "\n...(truncated, use get_subagent_result for full output)"
		}
	}
	return strings.Join([]string{
		"<task-notification>",
		"<task-id>" + c.id + "</task-id>",
		"<output-file>" + escapeXML(c.path) + "</output-file>",
		"<status>" + escapeXML(statusLabel(c.status, c.err)) + "</status>",
		"<summary>Agent \"" + escapeXML(c.description) + "\" " + string(c.status) + statusNote(c.status) + "</summary>",
		"<result>" + escapeXML(preview) + "</result>",
		fmt.Sprintf("<usage><total_tokens>%d</total_tokens><tool_uses>%d</tool_uses><duration_ms>%d</duration_ms></usage>",
			totalTokens(c.usage), c.toolUses, c.ended.Sub(c.started).Milliseconds()),
		"</task-notification>",
	}, "\n")
}

func escapeXML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func statusLabel(status runStatus, err string) string {
	switch status {
	case statusError:
		if err == "" {
			err = "unknown"
		}
		return "Error: " + err
	case statusPaused:
		return "Paused (turn limit)"
	case statusStopped:
		return "Stopped"
	case statusQueued, statusRunning, statusWaiting, statusCompleted:
		return "Done"
	}
	return "Done"
}

func statusNote(status runStatus) string {
	switch status {
	case statusStopped:
		return " (STOPPED BY THE USER before completion — output is partial; the task was NOT finished)"
	case statusPaused:
		return " (Paused (turn limit) — the task is unfinished; the result ends with the call that resumes it)"
	case statusQueued, statusRunning, statusWaiting, statusCompleted, statusError:
		return ""
	}
	return ""
}

func foregroundNote(status runStatus) string {
	switch status {
	case statusStopped:
		return " (STOPPED BY THE USER — everything the agent produced is above; the task is unfinished)"
	case statusPaused:
		return " (Paused (turn limit) — the task is unfinished; the call below resumes it)"
	case statusQueued, statusRunning, statusWaiting, statusCompleted, statusError:
		return ""
	}
	return ""
}

func partialSuffix(final string) string {
	if final == "" {
		return ""
	}
	return "\n\nPartial output before the failure:\n" + final
}

func orNoOutput(final string) string {
	if final == "" {
		return "No output."
	}
	return final
}

// totalTokens counts input, output, and cache writes; cache reads repeat the
// prefix on every request and are left out, as in the owner's package.
func totalTokens(u core.Usage) int { return u.Input + u.Output + u.CacheWrite }

func formatTokens(u core.Usage) string {
	n := totalTokens(u)
	switch {
	case n <= 0:
		return ""
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM tokens", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk tokens", float64(n)/1_000)
	}
	return fmt.Sprintf("%d tokens", n)
}

func formatDuration(v view) string {
	end := v.ended
	if end.IsZero() || live(v.status) {
		end = time.Now()
	}
	return fmt.Sprintf("%.1fs", end.Sub(v.started).Seconds())
}

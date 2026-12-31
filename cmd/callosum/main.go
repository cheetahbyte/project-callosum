package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computercli"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func main() {
	// Prevent accidental recursion before opening any runtime or reading
	// credentials. An inherited marker is not an authentication boundary.
	if os.Getenv("CALLOSUM_AGENT_SHELL") == "1" {
		_, _ = fmt.Fprintln(os.Stderr, "callosum: cannot launch the CLI from an agent shell; use the available session or delegation tools")
		os.Exit(2)
	}
	if filepath.Base(os.Args[0]) == "callosum-computer" {
		os.Exit(computercli.Legacy(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(run(os.Args[1:], safeOutput(os.Stdout), safeOutput(os.Stderr)))
}

// command is a parsed command line. The runtime validates and runs what
// it asks for; this package only translates it.
type command struct {
	sub        string   // "resume", "history", "read", "ask", "steer", "handoff" or empty for a prompt
	args       []string // positional arguments, including sub
	ephemeral  bool
	timeout    time.Duration
	budget     inference.Budget // the limit flags given; zero fields mean no count limit
	retain     bool
	requestID  string // blank unless given: the runtime names the request
	maxContext int
	mcpFile    string
	name       string
	placement  runtime.SessionPlacement
	machine    string
	choice     // the settings and skills the command line names
}

// parse parses a command line. help is true for no arguments or --help; ok
// is false for a usage error.
func parse(args []string) (c command, help, ok bool) {
	if len(args) == 0 {
		return c, true, false
	}
	var flags promptFlags
	set := parsePromptFlags(args, &flags)
	// Even --help=false must not submit a prompt.
	if set == nil || set["help"] {
		return c, set["help"], false
	}
	rest := flags.Args
	// Kong preserves the leading separator on passthrough arguments.
	separated := len(rest) > 0 && rest[0] == "--"
	if separated {
		rest = rest[1:]
	}
	c = command{
		args: rest, ephemeral: flags.Ephemeral, timeout: flags.Timeout,
		budget: inference.Budget{MaxRequests: flags.MaxRequests, MaxCalls: flags.MaxCalls},
		retain: flags.RetainContext, requestID: flags.RequestID, maxContext: flags.MaxContextBytes, mcpFile: flags.MCPServer,
		name: flags.Name, placement: runtime.SessionPlacement{Worktree: flags.Worktree, Branch: flags.Branch, Revision: flags.Revision}, machine: flags.Machine,
		choice: choice{upstream: flags.Upstream, model: flags.Model, effort: flags.Effort, skills: flags.Skill, attachments: flags.Attach},
	}
	if len(rest) > 0 {
		c.sub = subcommand(rest[0], flags.Ephemeral, separated)
	}
	// Work flags apply to a new durable run only: a prompt, resume with a
	// follow-up, or a handoff. Listing, inspection and history take none of
	// them. The context view takes only the limit it reports against. A
	// side question takes only a request ID and a timeout: it is text-only
	// and has no earlier context. Steering takes only a request ID: it runs
	// nothing. Limit flags also apply to an ephemeral run.
	contextView := c.sub == "resume" && len(rest) == 3 && rest[1] == "--context"
	work := !c.ephemeral && (c.sub == "" || c.sub == "resume" && len(rest) == 3 && !contextView || c.sub == "handoff")
	agent := work || c.ephemeral && c.sub == ""
	newChatFlags := set["name"] || set["worktree"] || set["branch"] || set["revision"] || set["machine"]
	misused := misusedFlags(c, set, work, contextView) || misusedChoice(c, set, agent) ||
		newChatFlags && (c.ephemeral || c.sub != "" || !validPlacementFlags(set, c.placement.Worktree, c.placement.Revision, c.placement.Branch, c.name, c.machine))
	badValue := set["mcp-server"] && strings.TrimSpace(c.mcpFile) == "" || invalidRunTimeout(set, c.timeout) || set["max-context-bytes"] && c.maxContext < 1 || c.maxContext > inference.MaxContextBytes || set["request-id"] && !runtime.ValidRequestID(c.requestID) ||
		invalidCountLimits(set, c.budget.MaxRequests, c.budget.MaxCalls)
	if misused || badValue || !validArguments(c.args, c.sub) {
		return c, false, false
	}
	return c, false, true
}

// An omitted timeout is unlimited; an explicit value must be positive.
func invalidRunTimeout(set map[string]bool, timeout time.Duration) bool {
	return set["timeout"] && timeout <= 0
}

// invalidCountLimits distinguishes an omitted flag from an explicit zero.
func invalidCountLimits(set map[string]bool, requests, calls int) bool {
	return set["max-requests"] && requests <= 0 || set["max-calls"] && calls <= 0
}

// misusedFlags rejects work flags on commands that start no agent run; the
// context view takes only --max-context-bytes. Steering runs nothing, so it
// also rejects a timeout.
func misusedFlags(c command, set map[string]bool, work, contextView bool) bool {
	rootOnly := c.budget != (inference.Budget{})
	durableOnly := set["retain-context"] || set["max-context-bytes"] && !contextView || set["request-id"] && c.sub != "ask" && c.sub != "steer"
	return set["mcp-server"] && !work && c.sub != "" || !work && (rootOnly && c.sub != "" || durableOnly) || c.sub == "steer" && set["timeout"]
}

// subcommand returns the subcommand a first argument names, or "" for a
// prompt: after "--", and with --ephemeral except for handoff, which is
// named so that run can refuse it plainly.
func subcommand(name string, ephemeral, prompt bool) string {
	switch {
	case prompt:
		return ""
	case name == "handoff":
		return name
	case ephemeral:
		return ""
	}
	if cmd, found := lookupCommand(name); found && cmd.run == nil {
		return name
	}
	return ""
}

// seams is set only by tests, to intercept the runtime this command hosts.
var seams runtime.Seams

// hostRuntime returns the runtime of this process: the data directory from
// CALLOSUM_HOME or the user's home, and the current directory as workspace.
// The runtime reports a path it cannot use when an operation needs it.
func hostRuntime() *runtime.Runtime {
	return hostRuntimeWithDelegation(nil)
}

func hostRuntimeWithDelegation(delegation *runtime.SomaDelegation) *runtime.Runtime {
	cwd, _ := os.Getwd()
	opts := runtimeOptions(dataDir(), cwd)
	opts.SomaDelegation = delegation
	return runtime.New(opts)
}

// dataDir is the data directory of this process, or "" if unknown.
func dataDir() string {
	home, _ := os.UserHomeDir()
	return runtime.DefaultDataDir(os.Getenv("CALLOSUM_HOME"), home)
}

// runtimeIn returns the runtime for a data directory and a workspace, with
// this process's environment as its defaults and the user's home for skills.
func runtimeIn(dataDir, workspace string) *runtime.Runtime {
	return runtime.New(runtimeOptions(dataDir, workspace))
}

func runtimeOptions(dataDir, workspace string) runtime.Options {
	return runtime.Options{DataDir: dataDir, Workspace: workspace, UserHome: userHome(), Environment: environment, Seams: seams}
}

func run(args []string, out, errOut io.Writer) int {
	return runWithSavedChat(args, out, errOut, hostedChatCommand)
}

type savedChatRunner func(*runtime.Runtime, runtime.Request, time.Duration, io.Writer, io.Writer) int

func runWithSavedChat(args []string, out, errOut io.Writer, savedChat savedChatRunner) int {
	if code, handled := dispatchCommand(args, out, errOut); handled {
		return code
	}
	c, help, ok := parse(args)
	switch {
	case help:
		return printUsage(out)
	case !ok:
		if c.sub == "read" {
			return syntaxMisuse(errOut, commandSyntax(newCLI("callosum read", &readCLI{}).Model.Node))
		}
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	rt := hostRuntime()
	req := runtime.Request{
		Prompt: c.args[len(c.args)-1], Ephemeral: c.ephemeral,
		Retain: c.retain, RequestID: c.requestID, MaxContextBytes: c.maxContext,
		Model: c.request(c.budget), Skills: c.skills, Attachments: c.attachments,
		Name: c.name, Placement: c.placement, Machine: c.machine,
	}
	switch {
	case c.sub == "config":
		return showSettings(rt, c.choice, out, errOut)
	case c.sub == "skills":
		return showSkills(rt, out, errOut)
	case c.sub == "history":
		return showWork(rt, c.args[1:], out, errOut)
	case c.sub == "read":
		return readJSON(rt, c.args[1:], out, errOut)
	case c.sub == "resume" && len(c.args) == 3 && c.args[1] == "--context":
		return contextView(rt, c.args[2], c.maxContext, out, errOut)
	case c.sub == "resume" && len(c.args) < 3:
		var id string
		if len(c.args) == 2 {
			id = c.args[1]
		}
		return inspect(rt, id, out, errOut)
	case c.sub == "resume":
		req.Conversation = c.args[1]
		// An explicit target is for the next turn, not a side question
		// about work that happens to be live in the conversation.
		req.NextTurn = c.upstream != "" || c.model != ""
	case c.sub == "ask":
		req.AskDuring = c.args[1]
	case c.sub == "steer":
		return steer(rt, c.args[1], c.args[2], c.requestID, errOut)
	case c.sub == "handoff" && c.ephemeral:
		_, _ = fmt.Fprintln(errOut, "callosum: a handoff starts a saved conversation from saved history, and --ephemeral saves nothing: drop --ephemeral; nothing was sent")
		return 1
	case c.sub == "handoff":
		req.HandoffOf = c.args[1]
	}
	if c.mcpFile != "" {
		var err error
		if req.MCPServerFile, err = filepath.Abs(c.mcpFile); err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: cannot resolve the MCP definition path; nothing was started or sent")
			return 2
		}
	}
	if !req.Ephemeral {
		return savedChat(rt, req, c.timeout, out, errOut)
	}
	return standaloneChatCommand(rt, req, c.timeout, out, errOut)
}

func standaloneChatCommand(rt *runtime.Runtime, req runtime.Request, timeout time.Duration, out, errOut io.Writer) int {
	// An interrupt is the request to stop; the timeout bounds the run and
	// every run it delegates to.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := runtime.RunContext(ctx, timeout)
	defer cancel()
	return stream(ctx, rt, req, out, errOut)
}

// stream performs req on rt, writes the root run's text to out and renders
// every other event on errOut. The exit status is the root run's.
func stream(ctx context.Context, rt *runtime.Runtime, req runtime.Request, out, errOut io.Writer) int {
	return streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		return rt.Run(ctx, req, func(e runtime.Event) {
			if req.Placement.Worktree && e.Kind == runtime.EventAccepted && e.ParentRunID == "" {
				var b strings.Builder
				accepted(&b, *e.Accepted, e.Accepted.Workspace)
				_, _ = io.WriteString(errOut, b.String())
				return
			}
			observe(e)
		})
	}, out, errOut)
}

// streamRun renders the run that start performs, as stream does.
func streamRun(ctx context.Context, start func(context.Context, func(runtime.Event)) (inference.Result, error), out, errOut io.Writer) int {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var writeErr error
	draining := false // the root ended; a failed write no longer stops anything
	emit := func(s string) {
		if s != "" && writeErr == nil {
			if _, writeErr = io.WriteString(out, s); writeErr != nil && !draining {
				cancel()
			}
		}
	}
	conclude := func(result inference.Result, err error) int {
		if refused, ok := errors.AsType[*runtime.RefusalError](err); ok {
			msg, code := refusal(refused)
			_, _ = fmt.Fprintln(errOut, "callosum:", msg)
			return code
		}
		if err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
			if _, ok := errors.AsType[*inference.InputError](err); ok {
				return 2
			}
			emit(result.Unstreamed)
			if result.RunID != "" {
				report(errOut, result)
			}
			return 1
		}
		emit(result.Unstreamed)
		report(errOut, result)
		if writeErr != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: could not write response")
			return 1
		}
		switch result.Outcome {
		case inference.OutcomeCompleted:
			return 0
		case inference.OutcomeCancelled:
			return 130
		default:
			return 1
		}
	}
	code, concluded := 0, false
	// The runtime calls observe one event at a time.
	observe := func(e runtime.Event) {
		switch {
		case e.Kind == runtime.EventProgress && e.ParentRunID == "" && e.Progress.Kind == inference.EventText:
			emit(e.Progress.Text)
		case e.Kind == runtime.EventDraining:
			// The answer and report are shown now; the exit status stays the root's.
			draining = true
			code, concluded = conclude(*e.Result, nil), true
			_, _ = fmt.Fprintf(errOut, "drain outstanding=%d\n", e.Outstanding)
		default:
			streamNotice(errOut, e)
		}
	}
	result, err := start(ctx, observe)
	if concluded {
		return code
	}
	return conclude(result, err)
}

func report(out io.Writer, r inference.Result) {
	var w strings.Builder // one write per line: other runs may be writing
	defer func() { _, _ = io.WriteString(out, w.String()) }()
	first := "unknown"
	if r.TimeToFirstText != nil {
		first = r.TimeToFirstText.String()
	}
	tokenReport := "tokens=unknown"
	if u := r.Usage; u != nil {
		tokenReport = fmt.Sprintf("input_tokens=%d output_tokens=%d cache_read=%d cache_write=%d", u.Input, u.Output, u.CacheRead, u.CacheWrite)
	}
	_, _ = fmt.Fprintf(&w, "run=%s outcome=%s partial=%t upstream_outcome=%s elapsed=%s ttft=%s %s", r.RunID, r.Outcome, r.Partial, r.Upstream, r.Elapsed, first, tokenReport)
	if r.Requests > 0 {
		_, _ = fmt.Fprintf(&w, " requests=%d calls=%d usage_partial=%t%s", r.Requests, r.ToolCalls, r.UsagePartial, nestedReport(r))
	}
	if len(r.CommentaryEnds) > 0 {
		data, _ := json.Marshal(r.CommentaryEnds)
		_, _ = fmt.Fprintf(&w, " commentary_ends=%s", data)
	}
	if r.FinishReason != "" {
		_, _ = fmt.Fprintf(&w, " finish=%q", r.FinishReason)
	}
	_, _ = fmt.Fprintln(&w)
	if r.Failure != nil {
		_, _ = io.WriteString(out, w.String())
		w.Reset()
		_, _ = fmt.Fprintln(&w, "callosum:", r.Failure)
	}
}

func printUsage(out io.Writer) int {
	if _, err := fmt.Fprintln(out, usage); err != nil {
		return 1
	}
	return 0
}

func validArguments(args []string, sub string) bool {
	var ok bool
	switch sub {
	case "resume":
		ok = len(args) <= 3 && (len(args) < 2 || args[1] != "--context" || len(args) == 3)
	case "handoff":
		ok = len(args) == 3
	case "history":
		ok = len(args) == 2 && args[1] != "--path" || len(args) == 3 && args[1] == "--path"
	case "ask", "steer":
		ok = len(args) == 3
	case "read":
		ok = validRead(args[1:])
	case "config", "skills":
		ok = len(args) == 1
	default:
		ok = len(args) == 1
	}
	if !ok {
		return false
	}
	for _, arg := range args {
		if strings.TrimSpace(arg) == "" {
			return false
		}
	}
	return true
}

// line writes the progress line of a run event, if it has one.
func line(errOut *strings.Builder, event inference.Event) {
	switch event.Kind {
	case inference.EventStarted:
		info := event.Run
		_, _ = fmt.Fprintf(errOut, "run=%s request=%s initiator=%s provider=soma upstream=%q model=%q\n", info.RunID, info.RequestID, info.Initiator, info.Upstream, info.Model)
	case inference.EventRequest:
		_, _ = fmt.Fprintf(errOut, "request=%s number=%d\n", event.Request.RequestID, event.Request.Number)
	case inference.EventTool:
		tool := event.Tool
		_, _ = fmt.Fprintf(errOut, "request=%s operation=%s tool=%s phase=%s%s", tool.RequestID, tool.OperationID, tool.Name, tool.Phase, toolDetail(tool))
		if tool.Phase == inference.ToolRunning {
			_, _ = fmt.Fprintf(errOut, " elapsed=%s\n", tool.Elapsed.Round(time.Second))
			return
		}
		if tool.Outcome != "" {
			_, _ = fmt.Fprintf(errOut, " outcome=%s elapsed=%s truncated=%t", tool.Outcome, tool.Elapsed, tool.Truncated)
		}
		if tool.ShellStatus != "" {
			_, _ = fmt.Fprintf(errOut, " shell_status=%s", tool.ShellStatus)
		}
		if tool.ExitCode != nil {
			_, _ = fmt.Fprintf(errOut, " exit_code=%d", *tool.ExitCode)
		}
		if tool.ChangedPath != "" {
			_, _ = fmt.Fprintf(errOut, " changed=%q", tool.ChangedPath)
		}
		_, _ = fmt.Fprintln(errOut)
	case inference.EventState:
		if event.State != inference.StateIdle { // shown with the yield, with its count
			_, _ = fmt.Fprintf(errOut, "state=%s\n", event.State)
		}
	case inference.EventSteering:
		s := event.Steering
		switch s.Phase {
		case inference.SteeringDelivered:
			_, _ = fmt.Fprintf(errOut, "steering=%s delivered request=%s\n", s.ID, s.RequestID)
		case inference.SteeringCallNotStarted:
			_, _ = fmt.Fprintf(errOut, "steering pending: call position=%d tool=%s not started\n", s.Position, s.Tool)
		case inference.SteeringSuperseded:
			_, _ = fmt.Fprintln(errOut, "steering pending: reply superseded before completion")
		}
	case inference.EventDelegation:
		d := event.Delegation
		switch d.Phase {
		case inference.DelegationDelivered:
			_, _ = fmt.Fprintf(errOut, "delegation child=%s delivered request=%s superseded=%t\n", d.ChildRunID, d.RequestID, d.Superseded)
		case inference.DelegationSuperseded:
			_, _ = fmt.Fprintln(errOut, "delegation result pending: stale final reply not used; the next request delivers the result")
		case inference.DelegationYielded:
			_, _ = fmt.Fprintf(errOut, "state=idle outstanding=%d\n", d.Outstanding)
		}
	case inference.EventContext:
		c := event.Context
		_, _ = fmt.Fprintf(errOut, "context_masked request=%s results=%d bytes=%d context_bytes=%d limit=%d headroom=%d\n",
			c.RequestID, c.Masked, c.MaskedBytes, c.ContextBytes, c.Limit, max(c.Limit-c.ContextBytes, 0))
	case inference.EventText:
		return // streamed directly to stdout
	case inference.EventActivity:
		return // private: only streamNotice writes it, on request
	}
}

func jsonCommand(name string, args []string, out, errOut io.Writer) int {
	var cli struct {
		JSON bool `required:""`
	}
	parsed, code := parseCLI("callosum "+name, &cli, args, out, errOut)
	if parsed == nil {
		return code
	}
	if !cli.JSON {
		return syntaxMisuse(errOut, contextSyntax(parsed))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	rt := hostRuntime()
	var result any
	if name == "models" {
		result = rt.ModelCatalog(ctx)
	} else {
		result = rt.ProviderUsage(ctx)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return 1
	}
	return 0
}

func modelsCommand(args []string, out, errOut io.Writer) int {
	return jsonCommand("models", args, out, errOut)
}
func usageCommand(args []string, out, errOut io.Writer) int {
	return jsonCommand("usage", args, out, errOut)
}

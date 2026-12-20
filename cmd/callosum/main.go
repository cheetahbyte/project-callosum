package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/delegation"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

const usage = `Usage: callosum [--interactive] [LIMIT FLAGS] [--timeout 30m] [--resume ID]
       callosum [WORK FLAGS] [--] "prompt"
       callosum [WORK FLAGS] resume ID "follow-up"
       callosum [WORK FLAGS] handoff ID "prompt"
       callosum [--request-id ID] [--timeout 30m] ask RUN_ID "question"
       callosum [--request-id ID] steer RUN_ID "message"
       callosum resume [ID]
       callosum [--max-context-bytes N] resume --context ID
       callosum history RUN_ID
       callosum history --path PATH
       callosum --ephemeral [TOOL FLAG] [LIMIT FLAGS] [--timeout 30m] [--] "prompt"

Work flags: [TOOL FLAG] [LIMIT FLAGS] [--retain-context] [--request-id ID]
            [--max-context-bytes N] [--timeout 30m]
Tool flags: --read-only | --allow-write | --allow-native
Limit flags: [--max-requests N] [--max-calls N]

By default no tools are available. Workspace modes can send file names
and contents to the model. Use --read-only to list, read and search the
current directory or --allow-write to also create and edit files. Edits persist after exit.
--allow-native additionally grants unrestricted shell execution as your OS
user, including outside this directory. Command output may reach the model.
A tool flag grants access for that run only; resume never restores an
earlier grant. A tool run also sends AGENTS.md from this directory (not
its parents), up to 32768 bytes of UTF-8 text, as untrusted project
guidance that grants nothing; stderr reports project_guidance=loaded with
its size and digest, or skipped with a reason. It counts toward
--max-context-bytes and is never saved. Runs without tools read nothing.

Without a prompt, on a terminal or with --interactive, callosum starts an
interactive session in this workspace: each line is a prompt, the first
starts a conversation and later ones continue it. It takes only limit
flags and --timeout, which bound each ordinary turn as they bound a
prompt; --resume ID, which shows a saved conversation and continues it;
and --interactive, which also reads prompts one per line from a pipe.
It takes no tool flag and sets no permissions of its own, so for now its
turns run without tools, as a prompt without a tool flag does. Every
turn is a saved run of this same program. While work is active, Enter
asks a separate contextual question without tools or limit flags; /steer
changes the work and never changes its limits.
Type /help for commands.

Ordinary prompts save local history: the conversation text and a work
history of model requests, tool operations, authority decisions, changed
paths and file digests, but no tool arguments, file contents, commands or
output. --retain-context also stores the run's replies, tool arguments and
tool results in the transcript so a later resume can send them again; the
work history still never holds them. Without it, resume sends a summary of
earlier tool calls. --request-id names the request so that resending it
starts nothing new (default: random). --max-context-bytes caps the context
resume rebuilds, from 1 to 262144 bytes (default 262144); a larger one is
refused before anything is sent, and nothing is ever cut or summarized to
fit. Use --ephemeral for unsaved runs.
resume --context ID shows, without contacting the model, how many bytes a
continuation would send for the earlier turns, the headroom left for a
prompt, and per turn its outcome, bytes, whether it is sent retained or as
a summary, and its calls of unknown effect.
handoff ID "prompt" starts a new conversation instead, whose first request
is a handoff record of conversation ID, then the prompt. The record quotes
every earlier prompt and delivered steering message, the safe tool record
of each turn (tool, state, changed path or exit code, unknown effects) and
the latest answer; it never holds other answers, tool arguments, tool
results or file contents, even of runs that retained them. It is checked
against --max-context-bytes and refused, never cut, if it does not fit.
Conversation ID is not changed and can still be continued. A handoff is
refused while that conversation is working or its delegated runs have not
settled. The new run has only the tool flag given to handoff.

--max-requests (1 to 64, default 32) and --max-calls (1 to 256, default
64) bound requests and calls in the tool-enabled run you start. A run
that needs more fails. Delegated children keep 8 and 16. --timeout
(default 30m) bounds the whole run and its children. shell runs in the
foreground: timeout_seconds may be up to 1800 but never outlasts
--timeout, and a running command shows a status line on stderr every 30s.
Interrupting stops the command but does not undo its effects.

A durable prompt first reports earlier runs that were interrupted or
stopped. Recovery never runs, retries or resumes anything: an operation
whose effect is unknown may have taken effect and is never retried.
resume lists conversations or shows one; history shows a saved run, or the
runs that changed a file in this directory. Neither contacts the model.
ask answers a question during a live run from this workspace, as a
separate run of the same agent with only the question as context and no
tools; the live run neither waits nor sees it.
resume ID "message" while the conversation's latest run is still working
sends a follow-up instead: a separate run of the same agent, without tools
or tool and retention flags, answered from a snapshot of that work (its
objective, steering and progress, but no tool arguments, results, file
contents or replies). The working run neither waits nor sees it.
steer changes a live run from this workspace instead: it records the
message, at most 16384 bytes, and the run delivers it before its next model
request. A tool call or final reply based on the old objective then does
not start or complete. Steering never changes the run's tools or grant.
steer contacts no model and needs no Soma settings.
A durable run with a tool flag may hand a brief to a separate child run
by itself; no flag or prompt enables or approves this. A child receives
only the brief, at most read-only access and never more than its parent.
Its result arrives in the parent automatically; there is nothing to wait
for or poll. If the parent finishes first, the process stays until the
children end or the original --timeout; interrupting stops them.
Set SOMA_URL, SOMA_TOKEN, SOMA_UPSTREAM and SOMA_MODEL. Use --timeout with
a positive duration.`

func main() { os.Exit(start(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

// command is a parsed command line.
type command struct {
	sub       string   // "resume", "history", "ask", "steer", "handoff" or empty for a prompt
	args      []string // positional arguments, including sub
	ephemeral bool
	timeout   time.Duration
	budget    inference.Budget // the root run's limits; children keep the defaults
	work      durable          // the new run's choices; conversation is set by run
}

// Limits of the run a user starts (--max-requests, --max-calls). A root
// can never spend more requests than its delegation tree.
const (
	defaultMaxRequests = 32
	maxMaxRequests     = delegation.MaxRequests
	defaultMaxCalls    = 64
	maxMaxCalls        = 256
)

// parse parses a command line. help is true for no arguments or --help; ok
// is false for a usage error.
func parse(args []string) (c command, help, ok bool) {
	flags := flag.NewFlagSet("callosum", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	ephemeral := flags.Bool("ephemeral", false, "")
	readOnly := flags.Bool("read-only", false, "")
	allowWrite := flags.Bool("allow-write", false, "")
	native := flags.Bool("allow-native", false, "")
	timeout := flags.Duration("timeout", 30*time.Minute, "")
	maxRequests := flags.Int("max-requests", defaultMaxRequests, "")
	maxCalls := flags.Int("max-calls", defaultMaxCalls, "")
	retain := flags.Bool("retain-context", false, "")
	requestID := flags.String("request-id", "", "")
	maxContext := flags.Int("max-context-bytes", inference.MaxContextBytes, "")
	// The interactive adapter pins a side question to the run it showed.
	liveFollowUp := flags.String("live-follow-up", "", "")
	err := flags.Parse(args)
	if len(args) == 0 || errors.Is(err, flag.ErrHelp) {
		return c, true, false
	}
	c = command{args: flags.Args(), ephemeral: *ephemeral, timeout: *timeout, budget: inference.Budget{MaxRequests: *maxRequests, MaxCalls: *maxCalls}, work: durable{
		access: grantedAccess(*readOnly, *allowWrite, *native), retain: *retain, requestID: *requestID, maxContext: *maxContext, liveFollowUp: *liveFollowUp,
	}}
	c.sub = subcommand(flags.Arg(0), *ephemeral, args[0] == "--")
	// Work flags apply to a new durable run only: a prompt, resume with a
	// follow-up, or a handoff. Listing, inspection and history take none of
	// them, and an earlier grant is never restored. The context view takes
	// only the limit it reports against. A side question takes only a
	// request ID: it never has tools or earlier context. Steering takes only
	// a request ID: it runs nothing. Tool and limit flags also apply to an
	// ephemeral run.
	contextView := c.sub == "resume" && flags.NArg() == 3 && flags.Arg(1) == "--context"
	work := !*ephemeral && (c.sub == "" || c.sub == "resume" && flags.NArg() == 3 && !contextView || c.sub == "handoff")
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	c.work.limited = set["max-requests"] || set["max-calls"]
	conflict := (*readOnly && *allowWrite) || (*native && (*readOnly || *allowWrite))
	misused := misusedFlags(c, set, work, contextView)
	badValue := *timeout <= 0 || *maxContext < 1 || *maxContext > inference.MaxContextBytes || set["request-id"] && !validRequestID(*requestID) || !validBudget(c.budget)
	if err != nil || conflict || misused || badValue || !validArguments(c.args, c.sub) {
		return c, false, false
	}
	if c.work.requestID == "" {
		c.work.requestID = rand.Text()
	}
	return c, false, true
}

// validBudget reports whether b is within the bounds of the limit flags.
func validBudget(b inference.Budget) bool {
	return b.MaxRequests >= 1 && b.MaxRequests <= maxMaxRequests && b.MaxCalls >= 1 && b.MaxCalls <= maxMaxCalls
}

// misusedFlags rejects work flags on commands that cannot start the
// required run; the context view takes only --max-context-bytes. Steering
// runs nothing, so it also rejects a timeout. --live-follow-up pins a
// follow-up, which takes no tool, limit or retention flag.
func misusedFlags(c command, set map[string]bool, work, contextView bool) bool {
	rootOnly := c.work.access != inference.AccessNone || c.work.limited
	durableOnly := set["retain-context"] || set["max-context-bytes"] && !contextView || set["request-id"] && c.sub != "ask" && c.sub != "steer"
	pinned := set["live-follow-up"] && (c.work.liveFollowUp == "" || c.sub != "resume" || len(c.args) != 3 || contextView || rootOnly || c.work.retain)
	return !work && (rootOnly && c.sub != "" || durableOnly) || c.sub == "steer" && set["timeout"] || pinned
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
	switch name {
	case "resume", "history", "ask", "steer":
		return name
	}
	return ""
}

func run(args []string, out, errOut io.Writer) int {
	c, help, ok := parse(args)
	switch {
	case help:
		return printUsage(out)
	case !ok:
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	case c.sub == "history":
		return showWork(c.args[1:], out, errOut)
	case c.sub == "resume" && len(c.args) == 3 && c.args[1] == "--context":
		return contextView(c.args[2], c.work.maxContext, out, errOut)
	case c.sub == "resume" && len(c.args) < 3:
		var id string
		if len(c.args) == 2 {
			id = c.args[1]
		}
		return inspect(id, out, errOut)
	case c.sub == "resume":
		c.work.conversation = c.args[1]
	case c.sub == "ask":
		c.work.sideOf, c.work.sideKind = c.args[1], history.SideQuestion
	case c.sub == "steer":
		return steer(c.args[1], c.args[2], c.work.requestID, errOut)
	case c.sub == "handoff" && c.ephemeral:
		_, _ = fmt.Fprintln(errOut, "callosum: a handoff starts a saved conversation from saved history, and --ephemeral saves nothing: drop --ephemeral; nothing was sent")
		return 1
	case c.sub == "handoff":
		c.work.handoffOf = c.args[1]
	}
	access := c.work.access
	prompt := c.args[len(c.args)-1]
	for _, key := range []string{"SOMA_URL", "SOMA_TOKEN", "SOMA_UPSTREAM", "SOMA_MODEL"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			_, _ = fmt.Fprintf(errOut, "callosum: set %s before running inference\n", key)
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if access == inference.AccessNative {
		_, _ = fmt.Fprintln(errOut, "callosum: unrestricted native shell enabled for this run")
	}
	errOut = &lineWriter{w: errOut} // runs of a delegation tree write concurrently
	invoke := inference.Run
	var drain func(context.Context)
	if !c.ephemeral {
		invoke = savedInvocation(c.work, errOut, &drain)
	} else if access != inference.AccessNone {
		workspace, err := openWorkspace(access)
		if err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum:", err)
			return 1
		}
		defer func() { _ = workspace.Close() }()
		tools := inference.Tools{Access: access, Call: workspace.Call, Guidance: projectGuidance(workspace, errOut)}
		if wrapCall != nil {
			tools.Call = wrapCall(tools.Call)
		}
		invoke = func(ctx context.Context, cfg inference.Config, prompt string, observe inference.Observer) (inference.Result, error) {
			return inference.RunEphemeral(ctx, cfg, prompt, observe, tools)
		}
	}
	code := stream(ctx, prompt, c.budget, invoke, out, errOut)
	if drain != nil {
		// The answer and report are shown; the exit status stays the root's.
		drain(ctx)
	}
	return code
}

// toolCall performs one tool call, like localtools.Workspace.Call.
type toolCall = func(context.Context, string, json.RawMessage) (string, error)

var errWorkspace = errors.New("cannot open current workspace with requested access")

func grantedAccess(readOnly, allowWrite, native bool) inference.Access {
	switch {
	case native:
		return inference.AccessNative
	case allowWrite:
		return inference.AccessWrite
	case readOnly:
		return inference.AccessReadOnly
	}
	return inference.AccessNone
}

// openWorkspace opens the current directory with the tools a grants.
func openWorkspace(a inference.Access) (*localtools.Workspace, error) {
	open := localtools.Open
	switch a {
	case inference.AccessNative:
		open = localtools.OpenNative
	case inference.AccessWrite:
		open = localtools.OpenWritable
	case inference.AccessNone, inference.AccessReadOnly:
	}
	ws, err := open(".")
	if err != nil {
		return nil, errWorkspace
	}
	return ws, nil
}

// projectGuidance reads the project guidance of a workspace opened for a
// tool grant and reports on diagnostics whether it was loaded, with its
// size and digest, or why it was skipped. Its content is never shown,
// logged or stored. It returns the content, or "" when skipped.
func projectGuidance(ws *localtools.Workspace, diagnostics io.Writer) string {
	g := ws.Guidance()
	if !g.Loaded() {
		_, _ = fmt.Fprintf(diagnostics, "project_guidance=skipped path=%s reason=%s\n", localtools.GuidanceFile, g.Skipped)
		return ""
	}
	_, _ = fmt.Fprintf(diagnostics, "project_guidance=loaded path=%s bytes=%d sha256=%s trust=untrusted\n", localtools.GuidanceFile, g.Size, g.SHA256)
	return g.Text
}

type invocation func(context.Context, inference.Config, string, inference.Observer) (inference.Result, error)

// stream runs the root run with budget and shows its progress.
func stream(ctx context.Context, prompt string, budget inference.Budget, invoke invocation, out, errOut io.Writer) int {
	cfg := inference.Config{
		Endpoint: os.Getenv("SOMA_URL"), Token: os.Getenv("SOMA_TOKEN"),
		Upstream: os.Getenv("SOMA_UPSTREAM"), Model: os.Getenv("SOMA_MODEL"),
		Budget: budget,
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var writeErr error
	emit := func(s string) {
		if s != "" && writeErr == nil {
			if _, writeErr = io.WriteString(out, s); writeErr != nil {
				cancel()
			}
		}
	}
	observe := func(event inference.Event) {
		if event.Kind == inference.EventText {
			emit(event.Text)
			return
		}
		progress(errOut, event)
	}
	result, err := invoke(ctx, cfg, prompt, observe)
	if exit, ok := errors.AsType[*exitError](err); ok {
		_, _ = fmt.Fprintln(errOut, "callosum:", exit.msg)
		return exit.code
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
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

func report(out io.Writer, r inference.Result) {
	var w strings.Builder // one write per line: other runs may be writing
	defer func() { _, _ = io.WriteString(out, w.String()) }()
	first := "unknown"
	if r.TimeToFirstText != nil {
		first = r.TimeToFirstText.String()
	}
	usage := "tokens=unknown"
	if u := r.Usage; u != nil {
		usage = fmt.Sprintf("input_tokens=%d output_tokens=%d cache_read=%d cache_write=%d", u.Input, u.Output, u.CacheRead, u.CacheWrite)
	}
	_, _ = fmt.Fprintf(&w, "run=%s outcome=%s partial=%t upstream_outcome=%s elapsed=%s ttft=%s %s", r.RunID, r.Outcome, r.Partial, r.Upstream, r.Elapsed, first, usage)
	if r.Requests > 0 {
		_, _ = fmt.Fprintf(&w, " requests=%d calls=%d usage_partial=%t", r.Requests, r.ToolCalls, r.UsagePartial)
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

// exitError ends an invocation before any run started, with a message and
// an exit status.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// maxRequestID is the longest request ID the history accepts, in bytes.
const maxRequestID = 256

func validRequestID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= maxRequestID && strings.IndexFunc(id, unicode.IsControl) < 0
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

// progress shows an event on errOut, writing each line at once.
func progress(errOut io.Writer, event inference.Event) {
	var b strings.Builder
	line(&b, event)
	if b.Len() > 0 {
		_, _ = io.WriteString(errOut, b.String())
	}
}

func line(errOut *strings.Builder, event inference.Event) {
	switch event.Kind {
	case inference.EventStarted:
		info := event.Run
		_, _ = fmt.Fprintf(errOut, "run=%s request=%s initiator=%s provider=soma upstream=%q model=%q\n", info.RunID, info.RequestID, info.Initiator, info.Upstream, info.Model)
	case inference.EventRequest:
		_, _ = fmt.Fprintf(errOut, "request=%s number=%d\n", event.Request.RequestID, event.Request.Number)
	case inference.EventTool:
		tool := event.Tool
		_, _ = fmt.Fprintf(errOut, "request=%s operation=%s tool=%s phase=%s", tool.RequestID, tool.OperationID, tool.Name, tool.Phase)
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
	case inference.EventText:
		return // streamed directly to stdout
	}
}

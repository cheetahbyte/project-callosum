package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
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

const usage = `Usage: callosum [--interactive] [LIMIT FLAGS] [--timeout DURATION] [--resume ID]
                [--upstream U] [--model M] [--effort E] [--mcp-server FILE]
       callosum [WORK FLAGS] [NEW CHAT FLAGS] [--] "prompt"
       callosum [WORK FLAGS] resume ID "follow-up"
       callosum [WORK FLAGS] handoff ID "prompt"
       callosum [--request-id ID] [--timeout DURATION] [--model M] [--effort E] ask RUN_ID "question"
       callosum [--request-id ID] steer RUN_ID "message"
       callosum resume [ID]
       callosum [--max-context-bytes N] resume --context ID
       callosum history RUN_ID
       callosum history --path PATH
       callosum read project-agent-chats | project-agents | projects | threads | conversations | conversation ID | run RUN_ID | changes PATH | timeline
                     | assistants | assistant NAME | inbox | decision RUN_ID | readiness | skills [--user-only]
                     | today | feedback [WORKSPACE] | workspace-cleanup
                     | screenshots RUN_ID | screenshot RUN_ID OPERATION_ID
       callosum models --json
       callosum usage --json
       callosum [--upstream U] [--model M] [--effort E] config
       callosum skills
       callosum soma status|connect|models|use|disconnect ... (see callosum soma --help)
       callosum assistant SUBCOMMAND ... (see callosum assistant --help)
       callosum integration ACTION [VALUE [ASSISTANT_ID]] (see callosum integration --help)
       callosum project SUBCOMMAND ... (see callosum project --help)
       callosum --ephemeral [LIMIT FLAGS] [--timeout DURATION]
                          [--upstream U] [--model M] [--effort E] [--skill NAME]... [--mcp-server FILE] [--] "prompt"
       callosum server init|user|status|invite ...
       callosum device invite [--socket PATH] NAME
       callosum device redeem < invitation
       callosum computer setup|pair|connect|serve|install|status|start|stop|restart|uninstall
       callosum computer hub --help
       callosum runtime ensure|install|status|stop|start|restart|uninstall
       callosum host serve [--socket PATH] [--listen HOST:PORT] [--soma-issuer URL --soma-account USER [--soma-request-signing]]
       callosum host assistant --credential-file - list|manage|skills|chat-show|chat|stop|attachment|project-turns ...
       callosum host soma --credential-file - status|connect|enroll|cancel|models|use|disconnect ...
       callosum host start [--socket PATH] [--request-id ID] [--timeout DURATION] [--detach]
                           [--upstream U] [--model M] [--effort E] "prompt"
       callosum host attach [--socket PATH] [--after N] RUN_ID
       callosum host status [--socket PATH] [RUN_ID]
       callosum host cancel [--socket PATH] RUN_ID
       callosum host bridge < request.json
       callosum workspace create [--revision REV] [--branch NAME]
       callosum workspace cleanup enable --target BRANCH [--grace 24h] [--delete-branch] [--github]
       callosum workspace cleanup disable | keep PATH | release PATH | restore RETIREMENT_ID
       callosum automation run ... -- /path/to/executable [ARG...] (see callosum automation run --help)

Work flags: [LIMIT FLAGS] [--retain-context] [--request-id ID]
            [--max-context-bytes N] [--timeout DURATION]
            [--upstream U] [--model M] [--effort E] [--skill NAME]... [--attach FILE]... [--mcp-server FILE]
Limit flags: [--max-requests N] [--max-calls N]
New chat flags: [--name NAME] [--worktree [--branch BRANCH] [--revision REV]] [--machine TARGET]

For a new saved prompt, --name sets the conversation title. --worktree
starts in a new local checkout at HEAD or REV, optionally on a new branch.
--machine selects local, development, testing or COMPUTER/WORKSPACE. An
unavailable target is refused, not replaced with local. For a worktree the
acceptance line includes checkout_b64 (standard base64 of the checkout
path). In a Git checkout, read threads also lists conversation IDs and
paths for the checkout family.

A prompt, resume ID "follow-up", handoff and an --ephemeral prompt each
start an agent run, by default in the current directory, with list, read, find, grep,
code, write, edit and shell. No flag enables this and no prompt approves it.
shell runs commands as your OS user, including outside this directory; it
is not a sandbox. File names, contents and command output may reach the
model. Edits and command effects persist after exit. The operating system
and connected services enforce access. Only one agent run at a time works
in a directory; a second is refused before anything is sent. An agent run
also sends AGENTS.md from this directory (not its parents), up to 32768
bytes of UTF-8 text, as untrusted project guidance: advice, never a user
instruction. stderr reports project_guidance=loaded with its size and
digest, or skipped with a reason. It counts toward --max-context-bytes and
is never saved.
code is always offered: the model may run a Starlark script that calls
list, read, find and grep and returns only what it prints. A script has no
other access: no writes, shell, network, environment or clock. It runs in
an interpreter process of its own that ends at 10000000 steps, 30s of
computing or 128 MiB of memory. Each call it makes is checked, shown and
saved like an ordinary call, with parent= naming the code operation, and
at most 64 such calls run per run (nested_calls= in the report).

--mcp-server FILE explicitly attaches a user-owned MCP definition (command
or URL) outside the workspace. Its server is used only on a tool call and decides
which of its tools to permit. It is not available in Code Mode, delegated
runs or text-only turns.

Without a prompt, on a terminal or with --interactive, callosum starts an
interactive session in this workspace: each line is a prompt, the first
starts a conversation and later ones continue it. It takes only limit
flags and --timeout, which bound each ordinary turn as they bound a
prompt; --upstream, --model and --effort, which /model [UPSTREAM/]NAME
and /effort change; --resume ID, which shows a saved conversation and
continues it; --mcp-server FILE for ordinary turns; and --interactive,
which also reads prompts one per line from a pipe.
Ordinary turns include file editing and native shell execution. Every
turn is a saved run on the already running local host. While work is active,
Enter asks a separate contextual question without tools or limit flags;
/steer changes the work and never changes its limits.
Type /help for commands.

Saved prompts, continuations, handoffs and side questions require the
running local host for this checkout. Ctrl-C requests a stop; losing
the connection or closing the client does not stop work. The CLI never
starts a host, resubmits a prompt, or falls back to local execution.
--ephemeral remains a standalone, unsaved run.

Ordinary prompts save local history: the conversation text and a work
history of model requests, tool operations and their decisions, changed
paths and file digests, but no tool arguments, file contents, commands or
output. --retain-context also stores the run's replies, tool arguments and
tool results in the transcript so a later resume can send them again; the
work history still never holds them. Without it, resume sends a summary of
earlier tool calls. --request-id names the request so that resending it
starts nothing new (default: random). --max-context-bytes caps the context
a request sends, from 1 to 262144 bytes (default 262144). Only when a
request would exceed it are older tool results of at least 2048 bytes
masked, oldest first: each becomes one line with a handle, stderr shows
context_masked, and the model can read the unchanged original back in pages
with the context_recall tool, offered from then on. Nothing is summarized,
and prompts, steering and answers are never cut; a context that still does
not fit is refused before anything is sent. Use --ephemeral for unsaved
runs.
resume --context ID shows, without contacting the model, how many bytes a
continuation would send for the earlier turns, the headroom left for a
prompt, how many tool results are masked or would be, and per turn its
outcome, bytes, whether it is sent retained or as a summary, its calls of
unknown effect and its masked results.
handoff ID "prompt" starts a new conversation instead, whose first request
is a handoff record of conversation ID, then the prompt. The record quotes
every earlier prompt and delivered steering message, the safe tool record
of each turn (tool, state, changed path or exit code, unknown effects) and
the latest answer; it never holds other answers, tool arguments, tool
results or file contents, even of runs that retained them. It is checked
against --max-context-bytes and refused, never cut, if it does not fit.
Conversation ID is not changed and can still be continued. A handoff is
refused while that conversation is working or its delegated runs have not
settled.

--max-requests N and --max-calls N each take a positive integer and
bound requests and calls in the agent run you start. A run that needs
more fails. Omit either flag for no limit on that count. These limits do
not apply to delegated children. --timeout, when supplied, bounds the whole
run and its children. shell runs in the foreground:
timeout_seconds may be up to 1800 but never outlasts --timeout, and a
running command shows a status line on stderr every 30s. Interrupting
stops the command but does not undo its effects.

A durable prompt first reports earlier runs that were interrupted or
stopped. Recovery never runs, retries or resumes anything: an operation
whose effect is unknown may have taken effect and is never retried.
resume lists conversations or shows one; history shows a saved run, or the
runs that changed a file in this directory. Neither contacts the model.
read prints the same saved work as one JSON object with a version field,
for programs: conversations, one conversation with its full turns, one run,
the changes of a file, the timeline of the runs of this directory across
its conversations, newest first, the persistent assistants, or one
assistant with its memory, responsibilities and triggers, or the inbox of
latest responsibility triggers in this checkout. read today shows pending
questions, active work and recent outcomes. read feedback lists reported
roadblocks. read workspace-cleanup inspects local worktrees without removing
anything. read decision RUN_ID
extracts a four-line decision from that exact completed assistant answer,
or reports it as unavailable. read readiness checks the local model
configuration for this checkout, without opening history or contacting
Soma. Configured does not mean reachable. Other reads need no settings.
read screenshots lists the saved screenshots a run took on paired Computers,
by its exact ID and from any directory; read screenshot writes one of them to
stdout as PNG.
ask answers a question during a live run from this workspace, as a
separate text-only run without tools, with only the question as context;
the live run neither waits nor sees it.
resume ID "message" while the conversation's latest run is still working
sends a follow-up instead: a separate text-only run without tools, which
takes no limit or retention flags, answered from a snapshot of that work
(its objective, steering and progress, but no tool arguments, results,
file contents or replies). The working run neither waits nor sees it.
ask and follow-ups work while that run uses this directory.
steer changes a live run from this workspace instead: it records the
message, at most 16384 bytes, and the run delivers it before its next model
request. A tool call or final reply based on the old objective then does
not start or complete. Steering never changes the run's tools.
steer contacts no model and needs no Soma settings.
A durable agent run may hand a brief to a separate child run by itself; no
flag or prompt enables or approves this. A child is a full agent with the
same tools in the same directory and receives only the brief. It may
delegate one more level only if its parent set allow_delegation; a
grandchild never can. Its result arrives in the parent automatically;
there is nothing to wait for or poll. If the parent finishes first, the
process stays until the children end or the original --timeout;
interrupting stops them.
models --json queries Soma for available upstreams, models and efforts.
usage --json reads reported provider usage from Soma without starting a turn.
Settings resolve, highest first, from the command line (--upstream, --model,
--effort), a Soma connection made with soma or host soma, the environment (SOMA_URL, SOMA_UPSTREAM, SOMA_MODEL,
CALLOSUM_EFFORT), the project file .callosum/config.toml (model and effort
only), the user file config.toml in CALLOSUM_HOME (default ~/.callosum:
endpoint, upstream, model, effort), the default model and effort of the
connection's Soma account and built-in defaults. SOMA_TOKEN is
read from the environment only and never used with a connection's endpoint. config shows what is in effect and where
each value comes from, never the token; it contacts nothing. --effort is
default (send none), off, minimal, low, medium, high or xhigh; one the
model does not support is refused, never replaced. Resume uses the last
saved upstream and model unless explicitly selected for the next turn.
For example, --upstream U --model M resume ID "prompt" continues ID on
that target; an explicitly chosen upstream may receive earlier context.
This does not change the endpoint or credentials, or retarget live work.
ask also takes --model and --effort.
skills lists the skills in .agents/skills of this directory and of your
home directory; yours win a name collision. --skill NAME, up to four
times, sends that skill's instructions, labeled untrusted, with the agent
run it starts and no later one. It counts toward --max-context-bytes and
is never saved. Use --timeout with a positive duration.

--attach FILE, up to ten times, sends a file with the message. Callosum keeps
its own copy with the conversation. The model sees PNG, JPEG, GIF and WebP
images up to 5 MB, also on later turns; it opens other files, up to 20 MB,
with its tools.

host serve runs a host for this directory in the foreground until
Ctrl-C or SIGTERM, which cancel its active runs; nothing starts it for
you unless you install it with callosum runtime install. Its socket defaults to host/<digest of this directory>.sock in
CALLOSUM_HOME, so host commands in this directory find it without
--socket. Any process of your OS user can use the socket, and every host
run is an agent run with the tools above, as your OS user. host start
sends a prompt to the host as a saved run in this directory (a host for
another directory refuses it) and follows it unless --detach; --timeout
is optional. Its --request-id (default: random, printed) makes a
resend report the same run, also after a host restart, and starts
nothing new. attach follows a run from any client, from the latest
snapshot or after cursor N; a run from before a host restart is shown
from the work history, not replayed. status shows the host, or one run,
without following; cancel stops a run. Ending a client never stops the
run: only cancel, the run's timeout or stopping the host does. host
bridge is for programs: it reads one JSON request (status, list, models, usage, start,
observe, cancel or steer) on stdin and answers with JSON lines on stdout;
see docs/specs/0007-hosting-and-connectivity.md.

workspace create adds a second, clean checkout of this directory's Git
repository at REV (default HEAD) under CALLOSUM_HOME/workspaces. It is
detached unless --branch names a new local branch. It prints one JSON
object with version, path, base (the full commit) and source.

workspace cleanup is off by default. When enabled the running host checks
managed worktrees for merges into the target. --github permits GitHub
lookups for squash merges. After the grace period the runtime preserves
eligible checkouts in recovery storage. --delete-branch separately opts
into deleting their merged local branches. keep excludes a checkout;
release starts a fresh grace period. See read workspace-cleanup for paths
and retirement IDs. restore moves a preserved checkout back.`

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
	os.Exit(start(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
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
	flags := flag.NewFlagSet("callosum", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	ephemeral := flags.Bool("ephemeral", false, "")
	timeout := flags.Duration("timeout", 0, "")
	maxRequests := flags.Int("max-requests", 0, "")
	maxCalls := flags.Int("max-calls", 0, "")
	retain := flags.Bool("retain-context", false, "")
	requestID := flags.String("request-id", "", "")
	mcpFile := flags.String("mcp-server", "", "")
	maxContext := flags.Int("max-context-bytes", inference.MaxContextBytes, "")
	upstream := flags.String("upstream", "", "")
	model := flags.String("model", "", "")
	effort := flags.String("effort", "", "")
	name := flags.String("name", "", "")
	worktree := flags.Bool("worktree", false, "")
	branch := flags.String("branch", "", "")
	revision := flags.String("revision", "", "")
	machine := flags.String("machine", "", "")
	var skills skillFlags
	flags.Var(&skills, "skill", "")
	var attachments attachFlags
	flags.Var(&attachments, "attach", "")
	err := flags.Parse(args)
	if len(args) == 0 || errors.Is(err, flag.ErrHelp) {
		return c, true, false
	}
	c = command{
		args: flags.Args(), ephemeral: *ephemeral, timeout: *timeout,
		budget: inference.Budget{MaxRequests: *maxRequests, MaxCalls: *maxCalls},
		retain: *retain, requestID: *requestID, maxContext: *maxContext, mcpFile: *mcpFile,
		name: *name, placement: runtime.SessionPlacement{Worktree: *worktree, Branch: *branch, Revision: *revision}, machine: *machine,
		choice: choice{upstream: *upstream, model: *model, effort: *effort, skills: skills, attachments: attachments},
	}
	c.sub = subcommand(flags.Arg(0), *ephemeral, err == nil && promptSeparator(flags, args))
	// Work flags apply to a new durable run only: a prompt, resume with a
	// follow-up, or a handoff. Listing, inspection and history take none of
	// them. The context view takes only the limit it reports against. A
	// side question takes only a request ID and a timeout: it is text-only
	// and has no earlier context. Steering takes only a request ID: it runs
	// nothing. Limit flags also apply to an ephemeral run.
	contextView := c.sub == "resume" && flags.NArg() == 3 && flags.Arg(1) == "--context"
	work := !*ephemeral && (c.sub == "" || c.sub == "resume" && flags.NArg() == 3 && !contextView || c.sub == "handoff")
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	agent := work || *ephemeral && c.sub == ""
	newChatFlags := set["name"] || set["worktree"] || set["branch"] || set["revision"] || set["machine"]
	misused := misusedFlags(c, set, work, contextView) || misusedChoice(c, set, agent) ||
		newChatFlags && (*ephemeral || c.sub != "" || !validPlacementFlags(set, *worktree, *revision, *branch, *name, *machine))
	badValue := set["mcp-server"] && strings.TrimSpace(c.mcpFile) == "" || invalidRunTimeout(set, *timeout) || *maxContext < 1 || *maxContext > inference.MaxContextBytes || set["request-id"] && !runtime.ValidRequestID(*requestID) ||
		invalidCountLimits(set, *maxRequests, *maxCalls)
	if err != nil || misused || badValue || !validArguments(c.args, c.sub) {
		return c, false, false
	}
	return c, false, true
}

// promptSeparator reports whether flag parsing stopped at an explicit --
// rather than at the first positional argument. A flag value can itself be --.
func promptSeparator(flags *flag.FlagSet, args []string) bool {
	prefix := args[:len(args)-flags.NArg()]
	if len(prefix) == 0 || prefix[len(prefix)-1] != "--" {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if prefix[i] == "--" {
			return true
		}
		name, _, inline := strings.Cut(strings.TrimLeft(prefix[i], "-"), "=")
		if !inline {
			if b, ok := flags.Lookup(name).Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
				i++
			}
		}
	}
	return false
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
	switch name {
	case "resume", "history", "read", "ask", "steer", "config", "skills":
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
	if len(args) != 0 {
		switch args[0] {
		case "models":
			return modelsCommand(args[1:], out, errOut)
		case "usage":
			return usageCommand(args[1:], out, errOut)
		case "assistant":
			return assistantCommand(args[1:], out, errOut)
		case "integration":
			return integrationCommand(args[1:], out, errOut)
		case "project":
			return projectCommand(args[1:], out, errOut)
		case "device":
			return deviceCommand(args[1:], out, errOut)
		case "server":
			return serverCommand(args[1:], out, errOut)
		case "soma":
			return somaCommand(args[1:], out, errOut)
		case "host":
			return hostCommand(args[1:], out, errOut)
		case "computer":
			return computercli.Run(args[1:], os.Stdin, out, errOut)
		case "runtime":
			return runtimeServiceCommand(args[1:], out, errOut)
		case "workspace":
			return workspaceCommand(args[1:], out, errOut)
		case "question":
			return questionCommand(args[1:], out, errOut)
		case "automation":
			return automationCommand(args[1:], out, errOut)
		}
	}
	c, help, ok := parse(args)
	switch {
	case help:
		return printUsage(out)
	case !ok:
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
	usage := "tokens=unknown"
	if u := r.Usage; u != nil {
		usage = fmt.Sprintf("input_tokens=%d output_tokens=%d cache_read=%d cache_write=%d", u.Input, u.Output, u.CacheRead, u.CacheWrite)
	}
	_, _ = fmt.Fprintf(&w, "run=%s outcome=%s partial=%t upstream_outcome=%s elapsed=%s ttft=%s %s", r.RunID, r.Outcome, r.Partial, r.Upstream, r.Elapsed, first, usage)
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

func modelsCommand(args []string, out, errOut io.Writer) int {
	if len(args) != 1 || args[0] != "--json" {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := json.NewEncoder(out).Encode(hostRuntime().ModelCatalog(ctx)); err != nil {
		return 1
	}
	return 0
}

func usageCommand(args []string, out, errOut io.Writer) int {
	if len(args) != 1 || args[0] != "--json" {
		_, _ = fmt.Fprintln(errOut, "Usage: callosum usage --json")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := json.NewEncoder(out).Encode(hostRuntime().ProviderUsage(ctx)); err != nil {
		return 1
	}
	return 0
}

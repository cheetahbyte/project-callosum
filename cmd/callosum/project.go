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
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const projectUsage = `Usage: callosum project create NAME
       callosum project attach NAME
       callosum project list
       callosum project status [NAME]
       callosum project agent add|remove ASSISTANT [PROJECT]
       callosum project chat [AGENT FLAGS] [--skill NAME] [--attach FILE]... ASSISTANT "message"
       callosum project assign [AGENT FLAGS] [--name NAME] [--machine TARGET] [--worktree [--revision REV] [--branch NEW]] ASSISTANT "instruction"
       callosum project takeover ASSISTANT CONVERSATION_ID
       callosum project turn [AGENT FLAGS] ASSISTANT CONVERSATION_ID "message"
       callosum project who CONVERSATION_ID
       callosum project machine development|testing [local|COMPUTER/WORKSPACE|--clear]

Agent flags: [--json] [--id ID] [--timeout DURATION] [--upstream U] [--model M] [--effort E]

A project is a named identity in CALLOSUM_HOME that spans the directories
(checkouts) attached to it: create attaches the current directory, attach
adds another one. A directory belongs to at most one project. Projects are
optional: direct prompts work the same with or without one, and creating
a project creates no agent.
agent add makes an existing assistant (callosum assistant create) a project
agent of PROJECT, by default the project of this directory; a project may have none, one or
several, and each is addressed by name, without a coordinator. An agent
keeps its memory to itself: its runs quote only its own
memory. agent remove ends the association; the project, the agent's work
and every conversation stay, also for direct work.
assign starts independent work: one saved agent run of that agent in a new
conversation in this directory unless --worktree provisions and attaches a
clean linked checkout, optionally at a revision or on a new branch.
--name sets the thread title. --machine selects local, development, testing,
or an exact paired COMPUTER/WORKSPACE. Roles are saved with project machine
and used only when explicitly selected. Find the checkout in project status; use
steer there to redirect the live run, or Ctrl-C here to cancel it.
takeover makes the agent responsible for
the next step of a saved conversation of this directory, started directly
or by another agent; it starts nothing and earlier runs keep who did them.
It is refused while the conversation has an active run: wait for that run
to end. turn asks the responsible agent to take that next step as a new
agent run; it never becomes a follow-up and is refused while a run is
active. Direct resume still works in any conversation and stays direct.
--id names an assignment or turn so that resending it starts nothing new.
chat, assign and turn stream like a prompt and end with an agent-run line on
stderr; with --json they print one JSON object {"version","run"} instead
of the answer. Every other subcommand prints one JSON object with a
version field: the project, the project list, {"version","work"} for
takeover, or the attribution of each run of a conversation for who.
None of these except chat, assign and turn contacts a model.`

// projectCommand runs `callosum project ...`. Each subcommand is one call
// into the runtime; this function only parses and renders.
func projectCommand(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		if len(args) == 0 {
			_, _ = fmt.Fprintln(errOut, projectUsage)
			return 2
		}
		return printText(out, projectUsage)
	}
	sub := args[0]
	if sub == "machine" {
		return projectMachine(args[1:], out, errOut)
	}
	flags := flag.NewFlagSet("callosum project", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	questions := flags.Bool("questions", false, "")
	asJSON := flags.Bool("json", false, "")
	id := flags.String("id", "", "")
	timeout := flags.Duration("timeout", 0, "")
	upstream := flags.String("upstream", "", "")
	model := flags.String("model", "", "")
	effort := flags.String("effort", "", "")
	worktree := flags.Bool("worktree", false, "")
	revision := flags.String("revision", "", "")
	machine := flags.String("machine", "", "")
	name := flags.String("name", "", "")
	branch := flags.String("branch", "", "")
	var skills skillFlags
	var attachments attachFlags
	if sub == "chat" {
		flags.Var(&skills, "skill", "")
		flags.Var(&attachments, "attach", "")
	}
	err := flags.Parse(args[1:])
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	pos := flags.Args()
	agentRun := sub == "assign" || sub == "turn" || sub == "chat"
	var allowed []string
	if agentRun {
		allowed = []string{"json", "id", "timeout", "upstream", "model", "effort"}
	}
	if sub == "chat" {
		allowed = append(allowed, "skill", "attach", "questions")
	}
	if sub == "assign" {
		allowed = append(allowed, "worktree", "revision", "branch", "name", "machine")
	}
	if err != nil || !validPlacementFlags(set, *worktree, *revision, *branch, *name, *machine) || len(skills) > 1 || set["skill"] && strings.TrimSpace(skills.single()) == "" || !projectArity(sub, pos) || !onlyFlags(set, allowed) || blank(pos) || invalidRunTimeout(set, *timeout) ||
		set["id"] && strings.TrimSpace(*id) == "" || set["upstream"] && strings.TrimSpace(*upstream) == "" || set["model"] && strings.TrimSpace(*model) == "" || set["effort"] && strings.TrimSpace(*effort) == "" {
		_, _ = fmt.Fprintln(errOut, projectUsage)
		return 2
	}
	rt := hostRuntime()
	if agentRun {
		opt := runtime.AgentRunOptions{Questions: sub == "chat" && (*questions || os.Getenv("CALLOSUM_INTERACTIVE_QUESTIONS") == "1"), ID: *id, Name: *name, Machine: *machine, Placement: runtime.SessionPlacement{Worktree: *worktree, Revision: *revision, Branch: *branch}, Skill: skills.single(), Attachments: attachments, Model: choice{upstream: *upstream, model: *model, effort: *effort}.request(inference.Budget{})}
		return projectAgentRun(rt, sub, pos, opt, *timeout, *asJSON, out, errOut)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	view, err := projectView(ctx, rt, sub, pos)
	if err != nil {
		return projectFailed(err, errOut)
	}
	return writeJSON(view, out, errOut)
}

func validPlacementFlags(set map[string]bool, worktree bool, revision, branch, name, machine string) bool {
	return (worktree || !set["revision"] && !set["branch"]) &&
		(!set["revision"] || strings.TrimSpace(revision) != "") &&
		(!set["branch"] || strings.TrimSpace(branch) != "") &&
		(!set["name"] || strings.TrimSpace(name) != "") &&
		(!set["machine"] || strings.TrimSpace(machine) != "")
}

// projectArity reports whether pos fits subcommand sub.
func projectArity(sub string, pos []string) bool {
	switch sub {
	case "create", "attach", "who":
		return len(pos) == 1
	case "list":
		return len(pos) == 0
	case "status":
		return len(pos) <= 1
	case "agent":
		return (len(pos) == 2 || len(pos) == 3) && (pos[0] == "add" || pos[0] == "remove")
	case "assign", "takeover", "chat":
		return len(pos) == 2
	case "turn":
		return len(pos) == 3
	}
	return false
}

// projectView performs a subcommand that starts no run and returns its
// JSON view.
func projectView(ctx context.Context, rt *runtime.Runtime, sub string, pos []string) (any, error) {
	switch sub {
	case "create":
		p, err := rt.CreateProject(ctx, pos[0])
		if err != nil {
			return nil, err
		}
		return rt.ReadProject(ctx, p.ID)
	case "attach":
		p, err := rt.ProjectByName(ctx, pos[0])
		if err == nil {
			_, err = rt.AttachToProject(ctx, p.ID)
		}
		if err != nil {
			return nil, err
		}
		return rt.ReadProject(ctx, p.ID)
	case "list":
		return rt.ReadProjects(ctx)
	case "who":
		return rt.ReadAttribution(ctx, pos[0])
	case "status":
		p, err := chosenProject(ctx, rt, pos)
		if err != nil {
			return nil, err
		}
		return rt.ReadProject(ctx, p.ID)
	}
	name := pos[1] // agent add|remove ASSISTANT
	if sub == "takeover" {
		name = pos[0]
	}
	p, a, err := projectAndAgent(ctx, rt, name)
	if sub == "agent" && len(pos) == 3 {
		p, err = rt.ProjectByName(ctx, pos[2])
		if err == nil {
			a, err = rt.AssistantByName(ctx, name)
		}
	}
	if err != nil {
		return nil, err
	}
	switch {
	case sub == "takeover":
		w, terr := rt.TakeOver(ctx, p.ID, a.ID, pos[1])
		if terr != nil {
			return nil, terr
		}
		return workView{Version: runtime.ReadVersion, Work: runtime.WorkView(w)}, nil
	case pos[0] == "add":
		_, err = rt.AddProjectAgent(ctx, p.ID, a.ID)
	default:
		_, err = rt.RemoveProjectAgent(ctx, p.ID, a.ID)
	}
	if err != nil {
		return nil, err
	}
	return rt.ReadProject(ctx, p.ID)
}

type workView struct {
	Version int              `json:"version"`
	Work    runtime.WorkItem `json:"work"`
}

type agentRunView struct {
	Version int                  `json:"version"`
	Run     runtime.AgentRunItem `json:"run"`
}

// chosenProject is the project named in pos, or that of this directory.
func chosenProject(ctx context.Context, rt *runtime.Runtime, pos []string) (runtime.Project, error) {
	if len(pos) == 1 {
		return rt.ProjectByName(ctx, pos[0])
	}
	return rt.ProjectHere(ctx)
}

// projectAndAgent returns the project of this directory and the assistant
// called name.
func projectAndAgent(ctx context.Context, rt *runtime.Runtime, name string) (runtime.Project, runtime.Assistant, error) {
	p, err := rt.ProjectHere(ctx)
	if err != nil {
		return p, runtime.Assistant{}, err
	}
	a, err := rt.AssistantByName(ctx, name)
	return p, a, err
}

// projectAgentRun runs assign or turn: streamed like a prompt with an
// agent-run line on stderr, or with asJSON one JSON object on out.
func projectAgentRun(rt *runtime.Runtime, sub string, pos []string, opt runtime.AgentRunOptions, timeout time.Duration, asJSON bool, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := runtime.RunContext(ctx, timeout)
	defer cancel()
	inspect, cancelInspect := context.WithTimeout(ctx, inspectTimeout)
	p, a, err := projectAndAgent(inspect, rt, pos[0])
	cancelInspect()
	if err != nil {
		return projectFailed(err, errOut)
	}
	stream := out
	if asJSON {
		stream = io.Discard
	}
	var run runtime.AgentRun
	var code int
	if sub == "chat" {
		run, code = localAgentChat(rt, p.ID, a.ID, pos[1], opt, timeout, stream, errOut)
	} else {
		code = streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
			opt.Observe = observe
			var result inference.Result
			var err error
			switch sub {
			case "assign":
				run, result, err = rt.AssignWork(ctx, p.ID, a.ID, pos[1], opt)
			default:
				run, result, err = rt.AgentTurn(ctx, p.ID, a.ID, pos[1], pos[2], opt)
			}
			return result, err
		}, stream, errOut)
	}
	if run.RequestID == "" {
		return code
	}
	item := runtime.AgentRunView(run)
	if asJSON {
		if c := writeJSON(agentRunView{Version: runtime.ReadVersion, Run: item}, out, errOut); c != 0 {
			return c
		}
		return code
	}
	_, _ = fmt.Fprintf(errOut, "agent-run request=%s work=%s run=%s conversation=%s outcome=%s live=%t\n",
		item.RequestID, run.WorkID, orNone(item.RunID), orNone(item.ConversationID), item.Outcome, item.Live)
	return code
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// projectFailed reports err: exit 2 for invalid input, else 1.
func projectFailed(err error, errOut io.Writer) int {
	_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
	if _, ok := errors.AsType[*inference.InputError](err); ok {
		return 2
	}
	return 1
}

// writeJSON writes v as one JSON object and a newline.
func writeJSON(v any, out, errOut io.Writer) int {
	data, err := json.Marshal(v)
	if err == nil {
		_, err = out.Write(append(data, '\n'))
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: could not write the result")
		return 1
	}
	return 0
}

func projectMachine(args []string, out, errOut io.Writer) int {
	if len(args) < 1 || len(args) > 2 || blank(args) {
		_, _ = fmt.Fprintln(errOut, projectUsage)
		return 2
	}
	rt := hostRuntime()
	if len(args) == 2 {
		target := args[1]
		if target == "--clear" {
			target = ""
		}
		if err := rt.SetMachinePreference(args[0], target); err != nil {
			return projectFailed(err, errOut)
		}
	}
	target, err := rt.MachinePreference(args[0])
	if err != nil {
		return projectFailed(err, errOut)
	}
	return writeJSON(struct {
		Version int    `json:"version"`
		Role    string `json:"role"`
		Target  string `json:"target"`
	}{runtime.ReadVersion, args[0], target}, out, errOut)
}

package main

import (
	"context"
	"encoding/json"
	"errors"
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
       callosum project agent add ASSISTANT [PROJECT]
       callosum project agent remove ASSISTANT [PROJECT]
       callosum project chat [--json] [--id ID] [--timeout DURATION] [--upstream U] [--model M] [--effort E] [--questions] [--skill NAME] [--attach FILE]... ASSISTANT MESSAGE
       callosum project assign [--json] [--id ID] [--timeout DURATION] [--upstream U] [--model M] [--effort E] [--name NAME] [--machine TARGET] [--worktree [--revision REV] [--branch NAME]] ASSISTANT INSTRUCTION
       callosum project takeover ASSISTANT CONVERSATION_ID
       callosum project turn [--json] [--id ID] [--timeout DURATION] [--upstream U] [--model M] [--effort E] ASSISTANT CONVERSATION_ID MESSAGE
       callosum project who CONVERSATION_ID
       callosum project machine development|testing [local|COMPUTER/WORKSPACE|--clear]`

type projectNameArgs struct {
	Name string `arg:""`
}

type projectAgentArgs struct {
	Assistant string  `arg:""`
	Project   *string `arg:"" optional:""`
}

type projectConversationArgs struct {
	Assistant      string `arg:""`
	ConversationID string `arg:""`
}

type projectRunFlags struct {
	JSON     bool
	ID       string
	Timeout  time.Duration `placeholder:"DURATION"`
	Upstream string
	Model    string
	Effort   string
}

type projectCLI struct {
	Create projectNameArgs `cmd:""`
	Attach projectNameArgs `cmd:""`
	List   struct{}        `cmd:""`
	Status struct {
		Name *string `arg:"" optional:""`
	} `cmd:""`
	Agent struct {
		Add    projectAgentArgs `cmd:""`
		Remove projectAgentArgs `cmd:""`
	} `cmd:""`
	Chat struct {
		Run       projectRunFlags `embed:""`
		Questions bool
		Skill     []string `sep:"none" placeholder:"NAME"`
		Attach    []string `sep:"none" placeholder:"FILE"`
		Assistant string   `arg:""`
		Message   string   `arg:""`
	} `cmd:""`
	Assign struct {
		Run         projectRunFlags `embed:""`
		Name        string
		Machine     string `placeholder:"TARGET"`
		Worktree    bool
		Revision    string `placeholder:"REV"`
		Branch      string
		Assistant   string `arg:""`
		Instruction string `arg:""`
	} `cmd:""`
	Takeover projectConversationArgs `cmd:""`
	Turn     struct {
		Run          projectRunFlags         `embed:""`
		Conversation projectConversationArgs `embed:""`
		Message      string                  `arg:""`
	} `cmd:""`
	Who struct {
		ConversationID string `arg:""`
	} `cmd:""`
	Machine struct {
		Role   string  `arg:"" placeholder:"development|testing"`
		Target *string `arg:"" optional:"" placeholder:"local|COMPUTER/WORKSPACE"`
		Clear  bool
	} `cmd:""`
}

func projectSyntaxArgs(args []string) []string {
	if len(args) == 0 {
		return args
	}
	switch args[0] {
	case "chat", "assign", "turn":
	default:
		return args
	}
	// The previous parser treated everything after the assistant as literal text.
	normalized := []string{args[0]}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || arg == "--help" || arg == "-h" {
			return append(normalized, args[i:]...)
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			return append(append(normalized, "--"), args[i:]...)
		}
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if !strings.HasPrefix(arg, "--") {
			arg = "-" + arg
		}
		normalized = append(normalized, arg)
		if !inline && i+1 < len(args) {
			switch name {
			case "id", "timeout", "upstream", "model", "effort", "skill", "attach", "name", "machine", "revision", "branch":
				i++
				normalized = append(normalized, args[i])
			}
		}
	}
	return normalized
}

func projectCommand(args []string, out, errOut io.Writer) int {
	var cli projectCLI
	parsed, code := parseServiceSyntax(&cli, "callosum project", projectUsage, projectSyntaxArgs(args), out, errOut)
	if parsed == nil {
		return code
	}
	if parsed.Selected() == nil {
		return syntaxMisuse(errOut, projectUsage)
	}
	set := commandFlags(parsed)
	sub := parsed.Selected().Name
	var pos []string
	switch sub {
	case "create":
		pos = []string{cli.Create.Name}
	case "attach":
		pos = []string{cli.Attach.Name}
	case "status":
		if cli.Status.Name != nil {
			pos = []string{*cli.Status.Name}
		}
	case "add", "remove":
		agent := cli.Agent.Add
		if sub == "remove" {
			agent = cli.Agent.Remove
		}
		pos = []string{sub, agent.Assistant}
		if agent.Project != nil {
			pos = append(pos, *agent.Project)
		}
		sub = "agent"
	case "agent":
		return syntaxMisuse(errOut, projectUsage)
	case "who":
		pos = []string{cli.Who.ConversationID}
	case "takeover":
		pos = []string{cli.Takeover.Assistant, cli.Takeover.ConversationID}
	case "machine":
		m := cli.Machine
		if strings.TrimSpace(m.Role) == "" {
			return syntaxMisuse(errOut, projectUsage)
		}
		if set["clear"] && (!m.Clear || m.Target != nil) || m.Target != nil && strings.TrimSpace(*m.Target) == "" {
			return syntaxMisuse(errOut, projectUsage)
		}
		if m.Target == nil {
			return projectMachine(m.Role, "", m.Clear, out, errOut)
		}
		return projectMachine(m.Role, *m.Target, true, out, errOut)
	case "assign", "turn", "chat":
		return runProjectCommand(&cli, sub, set, out, errOut)
	}
	if blank(pos) {
		return syntaxMisuse(errOut, projectUsage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	view, err := projectView(ctx, hostRuntime(), sub, pos)
	if err != nil {
		return projectFailed(err, errOut)
	}
	return writeJSON(view, out, errOut)
}

func runProjectCommand(cli *projectCLI, sub string, set map[string]bool, out, errOut io.Writer) int {
	var pos []string
	var run *projectRunFlags
	var opt runtime.AgentRunOptions
	switch sub {
	case "assign":
		a := cli.Assign
		if !validPlacementFlags(set, a.Worktree, a.Revision, a.Branch, a.Name, a.Machine) {
			return syntaxMisuse(errOut, projectUsage)
		}
		pos, run = []string{a.Assistant, a.Instruction}, &a.Run
		opt.Name, opt.Machine = a.Name, a.Machine
		opt.Placement = runtime.SessionPlacement{Worktree: a.Worktree, Revision: a.Revision, Branch: a.Branch}
	case "turn":
		pos, run = []string{cli.Turn.Conversation.Assistant, cli.Turn.Conversation.ConversationID, cli.Turn.Message}, &cli.Turn.Run
	default:
		c := cli.Chat
		if len(c.Skill) > 1 || set["skill"] && strings.TrimSpace(skillFlags(c.Skill).single()) == "" {
			return syntaxMisuse(errOut, projectUsage)
		}
		pos, run = []string{c.Assistant, c.Message}, &c.Run
		opt.Skill = skillFlags(c.Skill).single()
		opt.Questions = c.Questions || os.Getenv("CALLOSUM_INTERACTIVE_QUESTIONS") == "1"
		var attachments attachFlags
		for _, path := range c.Attach {
			if attachments.Set(path) != nil {
				return syntaxMisuse(errOut, projectUsage)
			}
		}
		opt.Attachments = attachments
	}
	if blank(pos) {
		return syntaxMisuse(errOut, projectUsage)
	}

	if invalidRunTimeout(set, run.Timeout) || set["id"] && strings.TrimSpace(run.ID) == "" || set["upstream"] && strings.TrimSpace(run.Upstream) == "" || set["model"] && strings.TrimSpace(run.Model) == "" || set["effort"] && strings.TrimSpace(run.Effort) == "" {
		return syntaxMisuse(errOut, projectUsage)
	}
	opt.ID = run.ID
	opt.Model = choice{upstream: run.Upstream, model: run.Model, effort: run.Effort}.request(inference.Budget{})
	return projectAgentRun(hostRuntime(), sub, pos, opt, run.Timeout, run.JSON, out, errOut)
}

func validPlacementFlags(set map[string]bool, worktree bool, revision, branch, name, machine string) bool {
	return (worktree || !set["revision"] && !set["branch"]) &&
		(!set["revision"] || strings.TrimSpace(revision) != "") &&
		(!set["branch"] || strings.TrimSpace(branch) != "") &&
		(!set["name"] || strings.TrimSpace(name) != "") &&
		(!set["machine"] || strings.TrimSpace(machine) != "")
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

func projectMachine(role, target string, set bool, out, errOut io.Writer) int {
	rt := hostRuntime()
	if set {
		if err := rt.SetMachinePreference(role, target); err != nil {
			return projectFailed(err, errOut)
		}
	}
	target, err := rt.MachinePreference(role)
	if err != nil {
		return projectFailed(err, errOut)
	}
	return writeJSON(struct {
		Version int    `json:"version"`
		Role    string `json:"role"`
		Target  string `json:"target"`
	}{runtime.ReadVersion, role, target}, out, errOut)
}

package main

import (
	"context"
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

const assistantUsage = `Usage: callosum assistant create NAME
       callosum assistant remove NAME
       callosum assistant avatar ID SHAPE MATERIAL COLOR
       callosum assistant avatar -- ID JSON
       callosum assistant profile ID [--set]
       callosum assistant remember NAME "text"
       callosum assistant memory-path NAME
       callosum assistant migrate-files
       callosum assistant assign NAME "objective"
       callosum assistant end RESPONSIBILITY_ID
       callosum assistant trigger [--trigger-id ID] [--timeout DURATION] [--model M] [--effort E] RESPONSIBILITY_ID
       callosum assistant schedule --trigger-id ID --at TIME --start-within DURATION --timeout DURATION [--model M] [--effort E] RESPONSIBILITY_ID
       callosum assistant on-event --source NAME [--source NAME ...] --kind build.failed [--subject TEXT] RESPONSIBILITY_ID
       callosum assistant event-rules
       callosum assistant remove-event-rule RULE_ID
       callosum assistant events [--limit N]
       callosum assistant watch-build JOB_ID
       callosum assistant listen-events --listen IP:PORT --sources-stdin
       callosum assistant on-commit [--timeout DURATION] RESPONSIBILITY_ID
       callosum assistant repeat --every DURATION --timeout DURATION RESPONSIBILITY_ID
       callosum assistant unrepeat RESPONSIBILITY_ID
       callosum assistant repeats
       callosum assistant serve
       callosum assistant ask NAME "prompt"
       callosum assistant chat [--upstream U] [--model M] [--effort E] [--skill NAME] [--attach FILE]... ID "message"
       callosum assistant chat-show ID
       callosum assistant followup [--request-id ID] [--timeout DURATION] [--model M] [--effort E] RESPONSIBILITY_ID "prompt"
       callosum assistant find [--assistant NAME] [--limit N] QUERY
       callosum assistant inbox
       callosum assistant watch
       callosum assistant status NAME

An assistant is a named identity in CALLOSUM_HOME with memory you give it
and responsibilities in a directory. Trigger starts work now; schedule
waits for one due time. Both start one saved agent run with the
tools and history of any prompt and no others. Its prompt names the
assistant and the objective and quotes the assistant's memory.
A responsibility is assigned, triggered and ended only from the directory
it was assigned in. End admits no new work; earlier work stays. Remove archives the assistant without deleting notes or
history; first end its responsibilities, detach it from projects, and let
its active work finish. An archived name remains reserved. avatar saves the
look clients show for assistant ID: a preset shape or a JSON proposal.
Bot Mascot v2 JSON can include a palette, features and mouth; the art's id
never selects the assistant. Until a look is chosen, clients show a
default derived from the ID. Instructions and memory are SOUL.md and
MEMORY.md in the assistant's directory; edit them with any editor. remember
appends to MEMORY.md and memory-path prints its path. migrate-files moves
instructions and notes from an earlier version into those files; it never
overwrites one and can be repeated.
--trigger-id names the trigger: sending it again starts
nothing new after its run was accepted. schedule waits in the foreground
for one trigger at an RFC3339 time, within its start window, with no retry.
The timeout bounds the run, not the wait. status shows the assistant,
its memory, responsibilities, triggers and outcomes without contacting
a model. Results go to stdout as key=value lines; a triggered run streams
like a prompt. profile reads by stable assistant ID and prints JSON;
--set replaces the profile from JSON instructions and skills on stdin.

chat streams a turn in the assistant's standalone conversation. Use the ID
printed by assistant create. No checkout is needed. Ctrl-C cancels the turn.
chat-show prints the saved transcript as JSON without contacting a model;
a new chat has no conversation ID and an empty list of turns.

on-event routes a signed webhook or explicitly watched build failure to an
active responsibility in this checkout. Repeat --source for multiple sources.
event-rules, events and rule changes print JSON. watch-build waits for one
host job with a request ID. listen-events accepts POST /events/NAME only
on an explicit loopback address. Supply a JSON array of objects with name
and secret on stdin. Each matched investigation can use local tools and
incur model costs. Ctrl-C stops the listener or watcher and its investigations.

on-commit watches local Git HEAD in the foreground. It starts from the
current revision without replay, and dispatches saved investigations of
later changes. Ctrl-C stops the watcher and its current investigation.

repeat saves an interval; keep assistant serve running in this checkout
for checks to run. Each uses the owner's model settings and native tools
and can incur model costs. Missed intervals are not replayed. Ctrl-C stops
the owner and its current check. unrepeat stops future checks only.
repeats and inbox inspect schedules and recent work without inference.
watch prints new settled results from this checkout, without inference
or replay. Ctrl-C stops only the watch.`

// assistantCommand runs `callosum assistant ...`. Each subcommand is one
// call into the runtime; this function only parses and renders.
func assistantCommand(args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		if len(args) == 0 {
			_, _ = fmt.Fprintln(errOut, assistantUsage)
			return 2
		}
		return printText(out, assistantUsage)
	}
	sub := args[0]
	switch sub {
	case "profile":
		return assistantProfileCommand(args[1:], os.Stdin, out, errOut)
	case "memory-path", "migrate-files":
		return memoryCommand(args, out, errOut)
	case "ask":
		return assistantAsk(args[1:], out, errOut)
	case "chat", "chat-show":
		return assistantChatCommand(sub, args[1:], out, errOut)
	case "find":
		return assistantFind(args[1:], out, errOut)
	case "followup":
		return assistantFollowUpCommand(args[1:], out, errOut)
	case "listen-events":
		return eventListener(args[1:], os.Stdin, out, errOut)
	case "on-event", "event-rules", "remove-event-rule", "events", "watch-build":
		return eventCommand(args, out, errOut)
	case "on-commit":
		return commitWatchCommand(args[1:], out, errOut)
	case "repeat", "unrepeat", "repeats", "serve":
		return repeatCommand(args, out, errOut)
	case "watch":
		return watchCommand(args[1:], out, errOut)
	}
	if sub == "inbox" && len(args) == 1 {
		return assistantInbox(hostRuntime(), out, errOut)
	}
	return assistantAction(sub, args[1:], out, errOut)
}

func assistantAction(sub string, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum assistant", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	triggerID := flags.String("trigger-id", "", "")
	timeout := flags.Duration("timeout", 0, "")
	atText := flags.String("at", "", "")
	startWithin := flags.Duration("start-within", 0, "")
	model := flags.String("model", "", "")
	effort := flags.String("effort", "", "")
	err := flags.Parse(args)
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	pos := flags.Args()
	allowed := map[string][]string{
		"trigger":  {"trigger-id", "timeout", "model", "effort"},
		"schedule": {"trigger-id", "at", "start-within", "timeout", "model", "effort"},
	}[sub]
	arity := map[string]int{"create": 1, "remove": 1, "avatar": 4, "remember": 2, "assign": 2, "end": 1, "trigger": 1, "schedule": 1, "status": 1}[sub]
	if sub == "avatar" && len(args) > 0 && args[0] == "--" && len(pos) == 2 {
		arity = 2
	}
	if err != nil || arity == 0 || len(pos) != arity || !onlyFlags(set, allowed) || blank(pos) ||
		sub == "trigger" && invalidRunTimeout(set, *timeout) ||
		set["model"] && strings.TrimSpace(*model) == "" || set["effort"] && strings.TrimSpace(*effort) == "" {
		_, _ = fmt.Fprintln(errOut, assistantUsage)
		return 2
	}
	rt := hostRuntime()
	if sub == "trigger" || sub == "schedule" {
		opt := runtime.TriggerOptions{TriggerID: *triggerID, Model: choice{model: *model, effort: *effort}.request(inference.Budget{})}
		if sub == "trigger" {
			return runAssistantWork(func(ctx context.Context, observe func(runtime.Event)) (runtime.AssistantWork, inference.Result, error) {
				opt.Observe = observe
				ctx, cancel := runtime.RunContext(ctx, *timeout)
				defer cancel()
				return rt.Trigger(ctx, pos[0], opt)
			}, out, errOut)
		}
		return scheduleAssistantWork(rt, pos[0], *atText, runtime.CheckInOptions{
			TriggerOptions: opt, StartWithin: *startWithin, Timeout: *timeout,
		}, out, errOut)
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	var lines []string
	switch sub {
	case "create":
		lines, err = created(rt.CreateAssistant(ctx, pos[0]))
	case "remove":
		var a runtime.Assistant
		a, err = rt.RemoveAssistant(ctx, pos[0])
		lines = []string{fmt.Sprintf("archived=%s name=%q", a.ID, a.Name)}
	case "avatar":
		lines, err = assistantAvatar(ctx, rt, pos)
	case "remember":
		lines, err = remembered(ctx, rt, pos[0], pos[1])
	case "assign":
		lines, err = assigned(ctx, rt, pos[0], pos[1])
	case "end":
		lines, err = ended(rt.EndResponsibility(ctx, pos[0]))
	case "status":
		lines, err = assistantStatus(ctx, rt, pos[0])
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		if _, ok := errors.AsType[*inference.InputError](err); ok {
			return 2
		}
		return 1
	}
	for _, l := range lines {
		if _, err := fmt.Fprintln(out, l); err != nil {
			return 1
		}
	}
	return 0
}

func assistantAvatar(ctx context.Context, rt *runtime.Runtime, pos []string) ([]string, error) {
	if len(pos) == 2 {
		return []string{"avatar=" + pos[0]}, rt.SetAssistantAvatarJSON(ctx, pos[0], pos[1])
	}
	a := runtime.AssistantAvatar{Shape: pos[1], Material: pos[2], Color: strings.ToLower(pos[3])}
	return []string{fmt.Sprintf("avatar=%s shape=%s material=%s color=%s", pos[0], a.Shape, a.Material, a.Color)}, rt.SetAssistantAvatar(ctx, pos[0], a)
}

func onlyFlags(set map[string]bool, allowed []string) bool {
	n := len(set)
	for _, name := range allowed {
		if set[name] {
			n--
		}
	}
	return n == 0
}

func blank(args []string) bool {
	for _, a := range args {
		if strings.TrimSpace(a) == "" {
			return true
		}
	}
	return false
}

func printText(out io.Writer, text string) int {
	if _, err := fmt.Fprintln(out, text); err != nil {
		return 1
	}
	return 0
}

func created(a runtime.Assistant, err error) ([]string, error) {
	return []string{fmt.Sprintf("assistant=%s name=%q", a.ID, a.Name)}, err
}

func remembered(ctx context.Context, rt *runtime.Runtime, name, text string) ([]string, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if err = rt.Remember(ctx, a.ID, text); err != nil {
		return nil, err
	}
	path, err := rt.MemoryPath(ctx, a.ID)
	return []string{fmt.Sprintf("remembered assistant=%s path=%q", a.ID, path)}, err
}

func assigned(ctx context.Context, rt *runtime.Runtime, name, objective string) ([]string, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return nil, err
	}
	r, err := rt.Assign(ctx, a.ID, objective)
	return []string{fmt.Sprintf("responsibility=%s assistant=%s workspace=%q", r.ID, r.AssistantID, r.Workspace)}, err
}

func ended(r runtime.Responsibility, err error) ([]string, error) {
	return []string{fmt.Sprintf("responsibility=%s assistant=%s state=ended ended=%s", r.ID, r.AssistantID, stamp(r.EndedAt))}, err
}

func scheduleAssistantWork(rt *runtime.Runtime, responsibilityID, atText string, opt runtime.CheckInOptions, out, errOut io.Writer) int {
	at, err := time.Parse(time.RFC3339, atText)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: --at requires an RFC3339 time")
		return 2
	}
	opt.At = at
	opt.Waiting = func(w runtime.CheckInWindow) {
		_, _ = fmt.Fprintf(errOut, "check-in state=waiting due=%s deadline=%s\n", w.At.Format(time.RFC3339Nano), w.Deadline.Format(time.RFC3339Nano))
	}
	return runAssistantWork(func(ctx context.Context, observe func(runtime.Event)) (runtime.AssistantWork, inference.Result, error) {
		opt.Observe = observe
		return rt.ScheduleCheckIn(ctx, responsibilityID, opt)
	}, out, errOut)
}

// runAssistantWork owns the foreground call and renders the ordinary run
// stream followed by its work link, if the trigger reached history.
func runAssistantWork(start func(context.Context, func(runtime.Event)) (runtime.AssistantWork, inference.Result, error), out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var work runtime.AssistantWork
	code := streamRun(ctx, func(ctx context.Context, observe func(runtime.Event)) (inference.Result, error) {
		w, result, err := start(ctx, observe)
		work = w
		return result, err
	}, out, errOut)
	if work.ID != "" {
		_, _ = fmt.Fprintln(errOut, workLine("trigger="+work.ID, work))
	}
	return code
}

// assistantStatus shows everything recorded about the assistant called
// name. It reads the store only.
func assistantStatus(ctx context.Context, rt *runtime.Runtime, name string) ([]string, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return nil, err
	}
	v, err := rt.InspectAssistant(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	lines := []string{fmt.Sprintf("assistant %s name=%q created=%s", v.Assistant.ID, v.Assistant.Name, stamp(v.Assistant.CreatedAt))}
	if v.MemoryProblem != "" {
		lines = append(lines, fmt.Sprintf("memory path=%q problem=%q", v.MemoryPath, v.MemoryProblem))
	} else {
		lines = append(lines, fmt.Sprintf("memory path=%q text=%q", v.MemoryPath, v.Memory))
	}
	for _, r := range v.Responsibilities {
		state := "active"
		if r.Ended() {
			state = "ended ended=" + stamp(r.EndedAt)
		}
		lines = append(lines, fmt.Sprintf("responsibility %s state=%s workspace=%q created=%s objective=%q", r.ID, state, r.Workspace, stamp(r.CreatedAt), r.Objective))
		for _, w := range r.Work {
			lines = append(lines, workLine("work "+w.ID, w))
		}
	}
	return lines, nil
}

// workLine shows a trigger with its run and the run's outcome; a trigger
// whose run was never accepted shows run=none outcome=not_accepted.
func workLine(head string, w runtime.AssistantWork) string {
	if w.RunID == "" {
		return fmt.Sprintf("%s responsibility=%s triggered=%s run=none outcome=not_accepted", head, w.ResponsibilityID, stamp(w.TriggeredAt))
	}
	return fmt.Sprintf("%s responsibility=%s triggered=%s run=%s conversation=%s outcome=%s live=%t",
		head, w.ResponsibilityID, stamp(w.TriggeredAt), w.RunID, w.ConversationID, w.Outcome, w.Live)
}

func stamp(t time.Time) string { return t.Format(time.RFC3339) }

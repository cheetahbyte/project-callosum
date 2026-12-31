package main

import (
	"io"
	"os"
	"strings"
	"time"
)

type assistantNameArg struct {
	Name string `arg:""`
}
type assistantResponsibilityArg struct {
	ID string `arg:"" name:"responsibility-id"`
}
type assistantModelFlags struct {
	Model  *string `help:"Select a model."`
	Effort *string `help:"Select reasoning effort."`
}
type assistantTriggerArgs struct {
	assistantResponsibilityArg
	assistantModelFlags
	TriggerID string         `name:"trigger-id" help:"Deduplicate work by trigger ID."`
	Timeout   *time.Duration `help:"Limit the run duration."`
}
type assistantScheduleArgs struct {
	assistantTriggerArgs
	At          string        `help:"Wait until this RFC3339 time."`
	StartWithin time.Duration `help:"Start within this window after the due time."`
}
type assistantChatArgs struct {
	assistantModelFlags
	Upstream  *string  `help:"Select an upstream."`
	Skill     []string `sep:"none" help:"Select one skill."`
	Attach    []string `sep:"none" help:"Attach a file (repeatable)."`
	Questions bool     `hidden:""`
	ID        string   `arg:""`
	Message   string   `arg:""`
}
type assistantFollowUpArgs struct {
	assistantResponsibilityArg
	assistantModelFlags
	RequestID *string        `name:"request-id" help:"Deduplicate by request ID."`
	Timeout   *time.Duration `help:"Limit the run duration."`
	Prompt    string         `arg:""`
}
type assistantFindArgs struct {
	Assistant *string `help:"Filter by assistant name."`
	Limit     int     `help:"Limit matches (default: 20)."`
	Query     string  `arg:""`
}
type assistantEventRuleArgs struct {
	assistantResponsibilityArg
	Source  []string `sep:"none" help:"Trusted event source (repeatable)."`
	Kind    string   `help:"Event kind, such as build.failed."`
	Subject string   `help:"Match this event subject."`
}
type assistantListenArgs struct {
	Listen       string `help:"Explicit loopback IP:port."`
	SourcesStdin bool   `help:"Read source names and secrets as JSON on stdin."`
}
type assistantRepeatArgs struct {
	assistantResponsibilityArg
	Every   time.Duration `help:"Time between checks."`
	Timeout time.Duration `help:"Limit each check's duration."`
}

type assistantCLI struct {
	Create assistantNameArg `cmd:"" help:"Create a named assistant."`
	Remove assistantNameArg `cmd:"" help:"Archive an assistant without deleting its history."`
	Avatar struct {
		ID         string   `arg:""`
		Appearance []string `arg:"" help:"SHAPE MATERIAL COLOR, or JSON after --."`
	} `cmd:"" help:"Set an assistant's appearance."`
	Profile struct {
		ID  string `arg:""`
		Set bool   `help:"Replace the profile from JSON on stdin."`
	} `cmd:"" help:"Read or replace an assistant profile."`
	Remember struct {
		assistantNameArg
		Text string `arg:""`
	} `cmd:"" help:"Append a note to assistant memory."`
	MemoryPath   assistantNameArg `cmd:"" help:"Print an assistant's memory file path."`
	MigrateFiles struct{}         `cmd:"" help:"Migrate older assistant instructions and notes into files."`
	Assign       struct {
		assistantNameArg
		Objective string `arg:""`
	} `cmd:"" help:"Assign a responsibility in this checkout."`
	End             assistantResponsibilityArg `cmd:"" help:"End a responsibility without deleting its history."`
	Trigger         assistantTriggerArgs       `cmd:"" help:"Start a saved responsibility run now."`
	Schedule        assistantScheduleArgs      `cmd:"" help:"Wait in the foreground for one scheduled run."`
	OnEvent         assistantEventRuleArgs     `cmd:"" help:"Route a trusted event to a responsibility."`
	EventRules      struct{}                   `cmd:"" help:"List event rules in this checkout."`
	RemoveEventRule struct {
		RuleID string `arg:"" name:"rule-id"`
	} `cmd:"" help:"Remove an event rule."`
	Events struct {
		Limit int `default:"50" help:"Limit delivery receipts."`
	} `cmd:"" help:"List event delivery receipts."`
	WatchBuild struct {
		JobID string `arg:"" name:"job-id"`
	} `cmd:"" help:"Watch one job for a build failure."`
	ListenEvents assistantListenArgs        `cmd:"" help:"Accept signed events on a loopback listener."`
	OnCommit     assistantTriggerWatchArgs  `cmd:"" help:"Investigate new local HEAD revisions without replay."`
	Repeat       assistantRepeatArgs        `cmd:"" help:"Schedule recurring checks; run serve to execute them."`
	Unrepeat     assistantResponsibilityArg `cmd:"" help:"Stop future recurring checks."`
	Repeats      struct{}                   `cmd:"" help:"List recurring checks without inference."`
	Serve        struct{}                   `cmd:"" help:"Run recurring checks in this checkout in the foreground."`
	Ask          struct {
		assistantNameArg
		Prompt string `arg:""`
	} `cmd:"" help:"Follow up by assistant name when unambiguous."`
	Chat     assistantChatArgs `cmd:"" help:"Send a message in an assistant's standalone chat."`
	ChatShow struct {
		ID string `arg:""`
	} `cmd:"" help:"Read the standalone chat transcript as JSON."`
	Followup assistantFollowUpArgs `cmd:"" help:"Follow up on a responsibility without running tools."`
	Find     assistantFindArgs     `cmd:"" help:"Search saved responsibility work; print links, not matched text."`
	Inbox    struct{}              `cmd:"" help:"Show recent responsibility work in this checkout."`
	Watch    struct{}              `cmd:"" help:"Watch newly settled work without inference or replay."`
	Status   assistantNameArg      `cmd:"" help:"Show assistant memory, responsibilities, and outcomes."`
}

type assistantTriggerWatchArgs struct {
	assistantResponsibilityArg
	Timeout *time.Duration `help:"Limit each investigation's duration."`
}

func assistantCommand(args []string, out, diag io.Writer) int {
	var cli assistantCLI
	ctx, code := parseCLI("callosum assistant", &cli, args, out, diag)
	if ctx == nil {
		return code
	}
	invalid := func() int { return syntaxMisuse(diag, contextSyntax(ctx)) }
	node := ctx.Selected()
	if node == nil {
		return invalid()
	}
	delimited := node.Name == "avatar" && (len(args) > 1 && args[1] == "--" || len(args) > 2 && args[2] == "--")
	return cli.run(node.Name, delimited, out, diag, invalid)
}

func (cli *assistantCLI) run(sub string, delimited bool, out, diag io.Writer, invalid func() int) int {
	switch sub {
	case "on-event", "event-rules", "remove-event-rule", "events", "watch-build", "on-commit", "repeat", "unrepeat", "repeats", "serve", "listen-events", "watch", "inbox":
		return cli.runAutomation(sub, out, diag, invalid)
	case "create", "remove", "avatar", "remember", "assign", "end", "status", "trigger", "schedule":
		return cli.runAction(sub, delimited, out, diag, invalid)
	case "profile":
		if blank([]string{cli.Profile.ID}) {
			return invalid()
		}
		return assistantProfileCommand(cli.Profile.ID, cli.Profile.Set, os.Stdin, out, diag)
	case "memory-path":
		if blank([]string{cli.MemoryPath.Name}) {
			return invalid()
		}
		return memoryPathCommand(cli.MemoryPath.Name, out, diag)
	case "migrate-files":
		return migrateFilesCommand(out, diag)
	case "ask":
		if blank([]string{cli.Ask.Name, cli.Ask.Prompt}) {
			return invalid()
		}
		return runAssistantAsk(cli.Ask.Name, cli.Ask.Prompt, out, diag)
	case "chat":
		c := cli.Chat
		if blank([]string{c.ID, c.Message}) || blank(c.Attach) || blank(c.Skill) || len(c.Skill) > 1 || !assistantChoiceValid(c.assistantModelFlags, c.Upstream) {
			return invalid()
		}
		return assistantChatCommand(c, out, diag)
	case "chat-show":
		if blank([]string{cli.ChatShow.ID}) {
			return invalid()
		}
		return assistantChatShow(cli.ChatShow.ID, out, diag)
	case "find":
		if cli.Find.Assistant != nil && *cli.Find.Assistant == "" {
			return invalid()
		}
		return assistantFind(cli.Find, out, diag)
	case "followup":
		c := cli.Followup
		if blank([]string{c.ID, c.Prompt}) || !assistantChoiceValid(c.assistantModelFlags, c.RequestID) || !assistantTimeoutValid(c.Timeout) {
			return invalid()
		}
		return assistantFollowUpCommand(c, out, diag)
	default:
		return invalid()
	}
}

func (cli *assistantCLI) runAutomation(sub string, out, diag io.Writer, invalid func() int) int {
	switch sub {
	case "listen-events":
		if cli.ListenEvents.Listen == "" || !cli.ListenEvents.SourcesStdin {
			return invalid()
		}
		return eventListener(cli.ListenEvents.Listen, os.Stdin, out, diag)
	case "on-event", "event-rules", "remove-event-rule", "events", "watch-build":
		if sub == "on-event" && (cli.OnEvent.ID == "" || len(cli.OnEvent.Source) == 0 || cli.OnEvent.Kind == "") || sub == "remove-event-rule" && cli.RemoveEventRule.RuleID == "" || sub == "watch-build" && cli.WatchBuild.JobID == "" {
			return invalid()
		}
		return eventCommand(sub, cli, out, diag)
	case "on-commit":
		c := cli.OnCommit
		if blank([]string{c.ID}) || !assistantTimeoutValid(c.Timeout) {
			return invalid()
		}
		return commitWatchCommand(c, out, diag)
	case "repeat":
		c := cli.Repeat
		if blank([]string{c.ID}) || c.Every <= 0 || c.Timeout <= 0 {
			return invalid()
		}
		return repeatCommand(c, out, diag)
	case "unrepeat":
		if blank([]string{cli.Unrepeat.ID}) {
			return invalid()
		}
		return unrepeatCommand(cli.Unrepeat.ID, out, diag)
	case "repeats":
		return repeatsCommand(out, diag)
	case "serve":
		return serveRepeats(hostRuntime(), diag)
	case "watch":
		return watchCommand(out, diag)
	case "inbox":
		return assistantInbox(hostRuntime(), out, diag)
	default:
		return invalid()
	}
}

func (cli *assistantCLI) runAction(sub string, delimited bool, out, diag io.Writer, invalid func() int) int {
	var pos []string
	switch sub {
	case "create":
		pos = []string{cli.Create.Name}
	case "remove":
		pos = []string{cli.Remove.Name}
	case "avatar":
		a := cli.Avatar
		if len(a.Appearance) != 3 && (len(a.Appearance) != 1 || !delimited) {
			return invalid()
		}
		pos = append([]string{a.ID}, a.Appearance...)
	case "remember":
		pos = []string{cli.Remember.Name, cli.Remember.Text}
	case "assign":
		pos = []string{cli.Assign.Name, cli.Assign.Objective}
	case "end":
		pos = []string{cli.End.ID}
	case "status":
		pos = []string{cli.Status.Name}
	case "trigger":
		c := cli.Trigger
		if blank([]string{c.ID}) || !assistantChoiceValid(c.assistantModelFlags) || !assistantTimeoutValid(c.Timeout) {
			return invalid()
		}
		return assistantTrigger(c, out, diag)
	case "schedule":
		c := cli.Schedule
		at, err := time.Parse(time.RFC3339, c.At)
		if err != nil || at.IsZero() || blank([]string{c.ID, c.TriggerID}) || !assistantChoiceValid(c.assistantModelFlags) || c.StartWithin <= 0 || assistantValue(c.Timeout) <= 0 {
			return invalid()
		}
		return scheduleAssistantWork(c, at, out, diag)
	default:
		return invalid()
	}
	if blank(pos) {
		return invalid()
	}
	return assistantAction(sub, pos, out, diag)
}

func assistantValue[T any](p *T) T {
	if p != nil {
		return *p
	}
	var zero T
	return zero
}

func assistantChoiceValid(c assistantModelFlags, extra ...*string) bool {
	for _, s := range append(extra, c.Model, c.Effort) {
		if s != nil && strings.TrimSpace(*s) == "" {
			return false
		}
	}
	return true
}

func assistantTimeoutValid(d *time.Duration) bool { return d == nil || *d > 0 }

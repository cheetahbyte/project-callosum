package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/kong"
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
		Appearance []string `arg:"" help:"SHAPE MATERIAL COLOR, or JSON after an initial --."`
	} `cmd:"" help:"Set an assistant's appearance."`
	Profile struct {
		ID  string `arg:""`
		Set bool   `help:"Replace the profile from JSON on stdin (after ID)."`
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

const assistantUsage = "Usage: callosum assistant <command> [flags]"

func assistantCommand(args []string, out, diag io.Writer) int {
	var cli assistantCLI
	helped := false
	parser, err := kong.New(&cli, kong.Name("callosum assistant"), kong.Writers(out, io.Discard),
		kong.Exit(func(int) { helped = true }), kong.HelpOptions{Compact: true, NoExpandSubcommands: true})
	if err != nil {
		_, _ = fmt.Fprintln(diag, "callosum: could not initialize assistant commands")
		return 1
	}
	var node *kong.Node
	if len(args) > 0 {
		for _, child := range parser.Model.Children {
			if child.Name == args[0] {
				node = child
				break
			}
		}
	}
	invalid := func() int {
		if node == nil {
			_, _ = fmt.Fprintln(diag, assistantUsage)
			_, _ = fmt.Fprintln(diag, `Run "callosum assistant --help" for commands.`)
		} else {
			_, _ = fmt.Fprintln(diag, "Usage: callosum assistant", node.Summary())
			_, _ = fmt.Fprintf(diag, "Run %q for more information.\n", "callosum assistant "+node.Name+" --help")
		}
		return 2
	}
	if node == nil {
		if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
			if _, helpErr := parser.Parse([]string{"--help"}); helped {
				return 0
			} else if helpErr != nil {
				return 1
			}
		}
		return invalid()
	}
	rest := args[1:]
	normalized, ok := assistantKongArgs(node, rest)
	if !ok {
		return invalid()
	}
	_, err = parser.Parse(append([]string{node.Name}, normalized...))
	if helped {
		return 0
	}
	if err != nil {
		return invalid()
	}
	return cli.run(node.Name, rest, out, diag, invalid)
}

func (cli *assistantCLI) run(sub string, rest []string, out, diag io.Writer, invalid func() int) int {
	switch sub {
	case "on-event", "event-rules", "remove-event-rule", "events", "watch-build", "on-commit", "repeat", "unrepeat", "repeats", "serve", "listen-events", "watch", "inbox":
		return cli.runAutomation(sub, out, diag, invalid)
	case "create", "remove", "avatar", "remember", "assign", "end", "status", "trigger", "schedule":
		return cli.runAction(sub, rest, out, diag, invalid)
	case "profile":
		return assistantProfileCommand(cli.Profile.ID, cli.Profile.Set, os.Stdin, out, diag)
	case "memory-path":
		if blank([]string{cli.MemoryPath.Name}) {
			return invalid()
		}
		return memoryCommand([]string{sub, cli.MemoryPath.Name}, out, diag)
	case "migrate-files":
		return memoryCommand([]string{sub}, out, diag)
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
		return commitWatchCommand(c.ID, assistantValue(c.Timeout), out, diag)
	case "repeat", "unrepeat", "repeats", "serve":
		c := cli.Repeat
		if sub == "repeat" && (blank([]string{c.ID}) || c.Every <= 0 || c.Timeout <= 0) || sub == "unrepeat" && blank([]string{cli.Unrepeat.ID}) {
			return invalid()
		}
		return repeatCommand(sub, c, cli.Unrepeat.ID, out, diag)
	case "watch":
		return watchCommand(out, diag)
	case "inbox":
		return assistantInbox(hostRuntime(), out, diag)
	default:
		return invalid()
	}
}

func (cli *assistantCLI) runAction(sub string, rest []string, out, diag io.Writer, invalid func() int) int {
	var pos []string
	switch sub {
	case "create":
		pos = []string{cli.Create.Name}
	case "remove":
		pos = []string{cli.Remove.Name}
	case "avatar":
		a := cli.Avatar
		if len(a.Appearance) != 3 && (len(a.Appearance) != 1 || len(rest) == 0 || rest[0] != "--") {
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
	case "trigger", "schedule":
		c := cli.Schedule
		if sub == "trigger" {
			c.assistantTriggerArgs = cli.Trigger
		}
		if blank([]string{c.ID}) || !assistantChoiceValid(c.assistantModelFlags) || sub == "trigger" && !assistantTimeoutValid(c.Timeout) {
			return invalid()
		}
		return assistantTrigger(sub, c, out, diag)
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

// Preserve legacy flag spelling and the boundary after which tokens are literal.
func assistantKongArgs(node *kong.Node, args []string) ([]string, bool) {
	switch node.Name {
	case "profile":
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			return []string{"--help"}, true
		}
		return args, (len(args) == 1 || len(args) == 2 && args[1] == "--set") && !strings.HasPrefix(args[0], "-") && !blank(args[:1])
	case "ask", "remove-event-rule", "watch-build", "memory-path", "inbox", "watch", "migrate-files", "event-rules":
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			return []string{"--help"}, true
		}
		if node.Name == "memory-path" && len(args) > 0 && strings.HasPrefix(args[0], "-") {
			return nil, false
		}
		return append([]string{"--"}, args...), true
	}
	return assistantFlagArgs(node, args)
}

func assistantFlagArgs(node *kong.Node, args []string) ([]string, bool) {
	var normalized []string
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			return append(normalized, args...), true
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			return append(append(normalized, "--"), args...), true
		}
		args = args[1:]
		name, inline, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if !hasValue && (name == "help" || name == "h") {
			return []string{"--help"}, true
		}
		flag := assistantFlag(node, name)
		if flag == nil {
			return nil, false
		}
		if !flag.IsBool() && !hasValue {
			if len(args) == 0 {
				return nil, false
			}
			inline, args = args[0], args[1:]
			hasValue = true
		}
		token, ok := assistantFlagToken(flag, inline, hasValue)
		if !ok {
			return nil, false
		}
		normalized = append(normalized, token)
	}
	return normalized, true
}

func assistantFlag(node *kong.Node, name string) *kong.Flag {
	for _, flag := range node.Flags {
		if flag.Name == name {
			return flag
		}
	}
	return nil
}

func assistantFlagToken(flag *kong.Flag, value string, hasValue bool) (string, bool) {
	token := "--" + flag.Name
	if !hasValue {
		return token, true
	}
	switch {
	case flag.IsBool():
		b, err := strconv.ParseBool(value)
		if err != nil {
			return "", false
		}
		value = strconv.FormatBool(b)
	case flag.Name == "limit":
		n, err := strconv.ParseInt(value, 0, strconv.IntSize)
		if err != nil {
			return "", false
		}
		value = strconv.FormatInt(n, 10)
	}
	return token + "=" + value, true
}

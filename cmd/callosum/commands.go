package main

import (
	"io"
	"os"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/cheetahbyte/project-callosum/internal/computercli"
)

type cliCommand struct {
	group, name, syntax string
	run                 func([]string, io.Writer, io.Writer) int
}

func commands() []cliCommand {
	return []cliCommand{
		{"Chat", "resume", `[ID ["follow-up"]] | --context ID`, nil},
		{"Chat", "handoff", `ID "prompt"`, nil},
		{"Chat", "history", "RUN_ID | --path PATH", nil},
		{"Chat", "ask", `RUN_ID "question"`, nil},
		{"Chat", "steer", `RUN_ID "message"`, nil},
		{"Chat", "question", "list | answer ID", questionCommand},
		{"Management", "project", "", projectCommand},
		{"Management", "assistant", "", assistantCommand},
		{"Management", "workspace", "", workspaceCommand},
		{"Management", "skills", "", nil},
		{"Management", "integration", "", integrationCommand},
		{"Management", "automation", "", automationCommand},
		{"Runtime", "server", "", serverCommand},
		{"Runtime", "host", "", hostCommand},
		{"Runtime", "computer", "", func(args []string, out, errOut io.Writer) int { return computercli.Run(args, os.Stdin, out, errOut) }},
		{"Runtime", "runtime", "", runtimeServiceCommand},
		{"Runtime", "device", "", deviceCommand},
		{"Runtime", "soma", "", somaCommand},
		{"Other", "config", "[--upstream U] [--model M] [--effort E]", nil},
		{"Other", "models", "--json", modelsCommand},
		{"Other", "usage", "--json", usageCommand},
		{"Other", "read", readSyntax, nil},
		{"Other", "completion", "bash | fish | zsh", completionCommand},
	}
}

func lookupCommand(name string) (cliCommand, bool) {
	for _, cmd := range commands() {
		if cmd.name == name {
			return cmd, true
		}
	}
	return cliCommand{}, false
}

const readSyntax = `project-agent-chats | project-agents | projects | threads
  conversations | conversation ID | run RUN_ID | changes PATH | timeline
  inbox | assistants | assistant NAME | decision RUN_ID | readiness
  skills [--user-only] | today | feedback [WORKSPACE] | workspace-cleanup
  screenshots RUN_ID | screenshot RUN_ID OPERATION_ID`

var usage string

func init() { usage = rootUsage() }

func rootUsage() string {
	var b strings.Builder
	b.WriteString(`Usage: callosum [flags] [--] "prompt"
       callosum [flags] COMMAND [args]`)
	group := ""
	for _, cmd := range commands() {
		if cmd.group != group {
			group = cmd.group
			b.WriteString("\n\n" + group + "\n  ")
		} else {
			b.WriteString("  ")
		}
		b.WriteString(cmd.name)
	}
	parser, err := kong.New(&promptFlags{}, kong.NoDefaultHelp())
	if err != nil {
		panic(err)
	}
	b.WriteString("\n\nFlags")
	width := 0
	for _, flag := range parser.Model.Flags {
		label := flag.String()
		if width == 0 || width+len(label) > 76 {
			b.WriteString("\n")
			width = 0
		}
		b.WriteString("  " + label)
		width += 2 + len(label)
	}
	return b.String()
}
func completionCommand(args []string, out, errOut io.Writer) int {
	var names []string
	for _, cmd := range commands() {
		names = append(names, cmd.name)
	}
	words := strings.Join(names, " ")
	if len(args) == 1 {
		switch args[0] {
		case "bash":
			return printText(out, `complete -W '`+words+`' callosum`)
		case "fish":
			return printText(out, `complete -c callosum -n __fish_use_subcommand -f -a '`+words+`'`)
		case "zsh":
			return printText(out, `compdef '_arguments "1:command:(`+words+`)"' callosum`)
		}
	}
	_, _ = io.WriteString(errOut, "Usage: callosum completion bash | fish | zsh\n")
	return 2
}
func dispatchCommand(args []string, out, errOut io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	cmd, found := lookupCommand(args[0])
	if !found {
		return 0, false
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") && (cmd.syntax != "" || cmd.run == nil) {
		return printText(out, strings.TrimSpace("Usage: callosum "+cmd.name+" "+cmd.syntax)), true
	}
	if cmd.run == nil {
		return 0, false
	}
	return cmd.run(args[1:], out, errOut), true
}

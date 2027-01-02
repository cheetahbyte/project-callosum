package main

import (
	"io"
	"os"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/cheetahbyte/project-callosum/internal/computercli"
)

type cliCommand struct {
	group, name string
	grammar     any
	run         func([]string, io.Writer, io.Writer) int
}

func commands() []cliCommand {
	return []cliCommand{
		{"Chat", "resume", &resumeArgs{}, nil},
		{"Chat", "handoff", &handoffArgs{}, nil},
		{"Chat", "history", &historyArgs{}, nil},
		{"Chat", "ask", &askArgs{}, nil},
		{"Chat", "steer", &steerArgs{}, nil},
		{"Chat", "question", nil, questionCommand},
		{"Management", "project", nil, projectCommand},
		{"Management", "assistant", nil, assistantCommand},
		{"Management", "workspace", nil, workspaceCommand},
		{"Management", "review", nil, reviewCommand},
		{"Management", "skills", nil, nil},
		{"Management", "integration", nil, integrationCommand},
		{"Management", "automation", nil, automationCommand},
		{"Runtime", "server", nil, serverCommand},
		{"Runtime", "host", nil, hostCommand},
		{"Runtime", "web", nil, webCommand},
		{"Runtime", "computer", nil, func(args []string, out, errOut io.Writer) int { return computercli.Run(args, os.Stdin, out, errOut) }},
		{"Runtime", "runtime", nil, runtimeServiceCommand},
		{"Runtime", "device", nil, deviceCommand},
		{"Runtime", "soma", nil, somaCommand},
		{"Other", "config", &modelFlags{}, nil},
		{"Other", "models", nil, modelsCommand},
		{"Other", "usage", nil, usageCommand},
		{"Other", "read", &readCLI{}, nil},
		{"Other", "version", nil, versionCommand},
		{"Other", "completion", nil, completionCommand},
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

type resumeArgs struct {
	Context  bool
	ID       string `arg:"" optional:""`
	FollowUp string `arg:"" optional:"" placeholder:"follow-up"`
}
type historyArgs struct {
	Path bool
	ID   string `arg:"" placeholder:"RUN_ID|PATH"`
}
type handoffArgs struct {
	ID     string `arg:""`
	Prompt string `arg:""`
}
type askArgs struct {
	RunID    string `arg:""`
	Question string `arg:""`
}
type steerArgs struct {
	RunID   string `arg:""`
	Message string `arg:""`
}

func (cmd cliCommand) parser() *kong.Kong {
	grammar := cmd.grammar
	if grammar == nil {
		grammar = &struct{}{}
	}

	return newCLI("callosum "+cmd.name, grammar, kong.NoDefaultHelp())
}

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
	parser := newCLI("callosum", &promptFlags{}, kong.NoDefaultHelp())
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
	var cli struct {
		Shell string `arg:"" enum:"bash,fish,zsh" placeholder:"bash|fish|zsh"`
	}
	parsed, code := parseCLI("callosum completion", &cli, args, out, errOut)
	if parsed == nil {
		return code
	}
	var names []string
	for _, cmd := range commands() {
		names = append(names, cmd.name)
	}
	words := strings.Join(names, " ")
	switch cli.Shell {
	case "bash":
		return printText(out, `complete -W '`+words+`' callosum`)
	case "fish":
		return printText(out, `complete -c callosum -n __fish_use_subcommand -f -a '`+words+`'`)
	default:
		return printText(out, `compdef '_arguments "1:command:(`+words+`)"' callosum`)
	}
}
func dispatchCommand(args []string, out, errOut io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	cmd, found := lookupCommand(args[0])
	if !found {
		return 0, false
	}
	if cmd.run == nil && len(args) >= 2 && (args[len(args)-1] == "--help" || args[len(args)-1] == "-h") && (len(args) == 2 || cmd.name == "read" && len(args) == 3) {
		node := cmd.parser().Model.Node
		if len(args) == 3 {
			for _, child := range node.Children {
				if child.Name == args[1] {
					node = child
					break
				}
			}
		}
		return printText(out, commandSyntax(node)), true
	}
	if cmd.run == nil {
		return 0, false
	}
	return cmd.run(args[1:], out, errOut), true
}

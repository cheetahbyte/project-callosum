package main

import (
	"context"
	"strings"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// builtin is a command the terminal runs itself. The one table drives both
// dispatch and the completion menu; any other slash command the host lists,
// a template or a skill, is sent to the host as a prompt.
type builtin struct {
	name   string
	desc   string
	args   argKind
	remote bool                       // also offered on a remote attachment, through the RPC calls every host has
	needs  func(terminalSession) bool // the capability it uses; nil when every session will do
	run    func(a *attachUI, args string)
}

// argKind says whether a command takes arguments and, in the menu, whether
// Enter runs it at once or completes it so that arguments can follow.
type argKind int

const (
	noArgs       argKind = iota // Enter runs it.
	optionalArgs                // Enter runs it without arguments; Tab leaves room for them.
	wantsArgs                   // Enter completes it, like Tab: usually typed with arguments.
)

var builtins = []builtin{
	{"model", "Pick a model, or refresh the model list", noArgs, true, offers[modelControls], (*attachUI).cmdModel},
	{"effort", "Pick the thinking level", noArgs, true, offers[thinkingControls], func(a *attachUI, _ string) { a.openEffortPicker() }},
	{"scoped", "Pick the models that /model offers and Ctrl+P switches between", noArgs, false, offers[scopedModelControls], func(a *attachUI, _ string) { a.hostedScoped() }},
	{"new", "Start a new session", noArgs, false, nil, func(a *attachUI, _ string) { a.switchTo = &hostedSwitch{} }},
	{"resume", "Continue an earlier session of this directory", noArgs, false, offers[resumeCatalog], func(a *attachUI, _ string) { a.hostedResume() }},
	{"cd", "Change the working directory, or return to the session directory", wantsArgs, false, offers[directoryControls], (*attachUI).hostedCD},
	{"compact", "Compact the conversation, optionally with instructions", optionalArgs, true, offers[compactControls], (*attachUI).cmdCompact},
	{"handoff", "Write a handoff document and continue from it in a new session", optionalArgs, false, offers[handoffControls], (*attachUI).hostedHandoff},
	{"btw", "Ask a side question without adding it to the conversation", wantsArgs, false, offers[asideControls], (*attachUI).hostedBtw},
	{"ro", "Toggle read-only mode", noArgs, true, offers[readOnlyControls], (*attachUI).cmdReadOnly},
	{"context", "Show what fills the context", noArgs, false, offers[contextControls], func(a *attachUI, _ string) { a.hostedContext() }},
	{"mcp", "Show MCP servers", noArgs, false, offersMCP, func(a *attachUI, _ string) { a.cmdMCP() }},
	{"tasks", "Show background commands and their output, or stop one with /tasks stop <id>", optionalArgs, false, offers[taskControls], (*attachUI).hostedTasks},
	{"agents", "Show the agents of this session", noArgs, false, offers[agentLister], func(a *attachUI, _ string) { a.hostedAgents() }},
	{"restart", "Restart the terminal client and reconnect to this session", noArgs, false, nil, func(a *attachUI, _ string) { a.hostedRestart() }},
	{"detach", "Return to the shell and keep the session, once its work finishes", noArgs, true, nil, (*attachUI).cmdDetach},
	{"quit", "Quit; asks first when that would stop work or other clients' session", noArgs, true, nil, (*attachUI).cmdQuit},
}

func findCommand(name string) (builtin, bool) {
	for _, c := range builtins {
		if c.name == name {
			return c, true
		}
	}
	return builtin{}, false
}

// commandEnabled reports whether c runs here: where it is offered, in a
// session with the capability it uses.
func (a *attachUI) commandEnabled(c builtin) bool {
	return a.commandOffered(c) && a.commandSupported(c)
}

func (a *attachUI) commandOffered(c builtin) bool {
	if !a.localHost {
		return c.remote || a.target.callosum && (c.name == "agents" || c.name == "mcp")
	}
	return c.name != "cd" || a.localSettings.ChangeDirectory
}

func (a *attachUI) commandSupported(c builtin) bool {
	return c.needs == nil || c.needs(a.client)
}

// command runs the built-in command of a submitted /name line and reports
// whether there was one. Other slash commands go to the host as prompts.
func (a *attachUI) command(trimmed string) bool {
	name, args, _ := strings.Cut(strings.TrimPrefix(trimmed, "/"), " ")
	return a.runCommand(name, strings.TrimSpace(args))
}

func (a *attachUI) runCommand(name, args string) bool {
	c, ok := findCommand(name)
	if ok && a.target.callosum && !a.commandOffered(c) {
		a.unsupported("/" + name)
		return true
	}
	if !ok || !a.commandOffered(c) {
		return false
	}
	if !a.commandSupported(c) {
		// Consumed here, or the host would take it for a prompt.
		a.unsupported("/" + name)
		return true
	}
	if (name == "resume" || name == "new") && a.refuseBusy("/"+name) {
		return true
	}
	c.run(a, args)
	return true
}

func (a *attachUI) cmdModel(args string) {
	if !a.localHost && !a.target.callosum {
		a.openModelPicker()
		return
	}
	a.hostedModelCommand(args)
}

func (a *attachUI) cmdQuit(string) { a.requestQuit() }

func (a *attachUI) cmdCompact(args string) {
	c, ok := capability[compactControls](a, "/compact")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		_, err := c.Compact(ctx, args)
		return nil, err
	})
}

func (a *attachUI) cmdReadOnly(string) {
	c, ok := capability[readOnlyControls](a, "/ro")
	if !ok {
		return
	}
	next := !a.state.ReadOnly
	a.doRPC(func(ctx context.Context) (func(), error) {
		if err := c.SetReadOnly(ctx, next); err != nil {
			return nil, err
		}
		return func() {
			a.state.ReadOnly = next
			if next {
				a.notice(tui.StyleDim, "Read-only mode on.")
			} else {
				a.notice(tui.StyleDim, "Read-only mode off.")
			}
			a.drawAll()
		}, nil
	})
}

// slashCommands lists the commands the menu offers: the enabled built-ins,
// then the templates and skills the host announced. A name the host lists
// that is also a built-in appears once, as the built-in.
func (a *attachUI) slashCommands() []terminalapi.SlashCommand {
	out := make([]terminalapi.SlashCommand, 0, len(builtins)+len(a.commands))
	for _, c := range builtins {
		if !a.commandEnabled(c) {
			continue
		}
		args := "none"
		switch c.args {
		case noArgs:
			args = "none"
		case optionalArgs:
			args = "optional"
		case wantsArgs:
			args = "complete"
		}
		out = append(out, terminalapi.SlashCommand{Name: c.name, Description: c.desc, Kind: "builtin", Args: args})
	}
	for _, c := range a.commands {
		if _, builtin := findCommand(c.Name); c.Kind != "builtin" && !builtin {
			out = append(out, c)
		}
	}
	return out
}

const detailWidth = 80

// completionItems are the entries of the completion menu: for the first word
// every command, otherwise the skills alone, as /skill:<name>.
func (a *attachUI) completionItems(first bool) []tui.Item {
	var items []tui.Item
	for _, c := range a.slashCommands() {
		if !first && c.Kind != "skill" {
			continue
		}
		if c.Name == "" || cleanLine(c.Name) != c.Name || strings.ContainsAny(c.Name, " /\t\r\n") {
			continue
		}
		value := "/" + c.Name
		item := tui.Item{Label: value, Value: value, Detail: cutWidth(cleanLine(c.Description), detailWidth), Args: c.Args != "none", Optional: c.Args == "optional"}
		if c.Kind == "skill" {
			item.Alias = strings.TrimPrefix(c.Name, "skill:")
		}
		items = append(items, item)
	}
	return items
}

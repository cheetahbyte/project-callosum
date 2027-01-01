package rpc

import "strings"

// BuiltinCommands also lets clients complete commands against older hosts.
func BuiltinCommands() []SlashCommand {
	return []SlashCommand{
		{Name: "model", Description: "Pick a model", Kind: "builtin", Args: "none"},
		{Name: "effort", Description: "Pick the thinking level", Kind: "builtin", Args: "none"},
		{Name: "compact", Description: "Compact the conversation, optionally with instructions", Kind: "builtin", Args: "optional"},
		{Name: "ro", Description: "Toggle read-only mode", Kind: "builtin", Args: "none"},
		{Name: "detach", Description: "Disconnect this client", Kind: "builtin", Args: "none"},
		{Name: "quit", Description: "Quit this client", Kind: "builtin", Args: "none"},
	}
}

func (d *driver) helloResult() helloResult {
	commands := BuiltinCommands()
	seen := make(map[string]bool)
	for _, c := range commands {
		seen[c.Name] = true
	}
	for _, t := range d.sess.Templates {
		if seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		description := strings.TrimSpace(t.Description)
		if description == "" {
			description, _, _ = strings.Cut(strings.TrimSpace(t.Body), "\n")
		}
		commands = append(commands, SlashCommand{Name: t.Name, Description: description, Kind: "template", Args: "complete"})
	}
	for _, sk := range d.sess.Skills {
		commands = append(commands, SlashCommand{Name: "skill:" + sk.Name, Description: sk.Description, Kind: "skill", Args: "complete"})
	}
	return helloResult{Version: version, State: d.state(), Warnings: nonnilStrings(d.sess.Warnings), Commands: commands}
}

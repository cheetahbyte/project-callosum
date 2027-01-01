package inference

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/soma/pkg/soma"
)

const (
	StartCommandName  = "start_command"
	CommandOutputName = "command_output"
	StopCommandName   = "stop_command"
)

var (
	startCommandFields = []field{
		{name: "command", required: true, nonEmpty: true, desc: "The command line, run by /bin/sh -c."},
		{name: "cwd", nonEmpty: true, desc: "Working directory relative to the workspace root; defaults to the root."},
		{name: "timeout_seconds", number: true, min: 1, max: 86400, desc: "Seconds before the command is stopped; defaults to 1800."},
	}
	commandOutputFields = []field{{name: "command_id", nonEmpty: true, desc: "ID from start_command. Omit to list this conversation's commands."}}
	stopCommandFields   = []field{{name: "command_id", required: true, nonEmpty: true, desc: "ID from start_command."}}
)

func withBackground(tools toolset, next toolHandler, run func(context.Context, string, json.RawMessage) (string, error)) (toolset, toolHandler) {
	if run == nil || next == nil {
		return tools, next
	}
	specs := []soma.ToolSpec{
		spec(StartCommandName, "Use this for background shell jobs instead of shell with &, nohup, or a subagent. Pass the foreground command (e.g. sleep 30) and get its ID immediately. It runs as the OS user beside your own work and can see files while you edit them. It keeps running after this turn. When it ends by itself, a notification arrives in this conversation, so do not poll for it."),
		spec(CommandOutputName, "Read the state and latest output of a background command, or list this conversation's commands. Returns immediately."),
		spec(StopCommandName, "Stop a background command and its child processes. A command stopped this way sends no notification."),
	}
	return extend(tools, specs...), func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		switch name {
		case StartCommandName, CommandOutputName, StopCommandName:
			return run(ctx, name, args)
		}
		return next(ctx, name, args)
	}
}

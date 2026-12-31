package main

import (
	"io"

	"time"

	"github.com/alecthomas/kong"
)

type promptFlags struct {
	Ephemeral       bool
	Timeout         time.Duration `placeholder:"DURATION"`
	MaxRequests     int           `placeholder:"N"`
	MaxCalls        int           `placeholder:"N"`
	RetainContext   bool
	RequestID       string `name:"request-id" placeholder:"ID"`
	MaxContextBytes int    `placeholder:"N"`
	MCPServer       string `name:"mcp-server" placeholder:"FILE"`
	Upstream        string `placeholder:"U"`
	Model           string `placeholder:"M"`
	Effort          string `placeholder:"E"`
	Name            string `placeholder:"NAME"`
	Worktree        bool
	Branch          string            `placeholder:"BRANCH"`
	Revision        string            `placeholder:"REV"`
	Machine         string            `placeholder:"TARGET"`
	Skill           []string          `sep:"none" placeholder:"NAME"`
	Attach          promptAttachments `sep:"none" placeholder:"FILE"`
}

type promptAttachments attachFlags

func (a *promptAttachments) Decode(ctx *kong.DecodeContext) error {
	var path string
	if err := ctx.Scan.PopValueInto("attachment", &path); err != nil {
		return err
	}
	return (*attachFlags)(a).Set(path)
}

func parsePromptFlags(args []string, values *promptFlags) (rest []string, set map[string]bool, separated, help, ok bool) {
	parser, err := kong.New(values, kong.Name("callosum"), kong.NoDefaultHelp(), kong.Writers(io.Discard, io.Discard))
	if err != nil {
		return nil, nil, false, false, false
	}
	prefix, rest, separated, help, ok := splitFlagPrefix(parser.Model.Flags, args)
	if !ok {
		return nil, nil, false, false, false
	}
	ctx, err := parser.Parse(prefix)
	if err != nil { // Parser diagnostics may contain private arguments.
		return nil, nil, false, false, false
	}
	set = commandFlags(ctx)
	if help {
		rest = nil
	}
	return rest, set, separated, help, true
}

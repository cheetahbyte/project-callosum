package main

import "github.com/alecthomas/kong"

type promptFlags struct {
	modelFlags
	runFlags
	Help            bool `short:"h"`
	Ephemeral       bool
	MaxRequests     int `placeholder:"N"`
	MaxCalls        int `placeholder:"N"`
	RetainContext   bool
	MaxContextBytes int    `placeholder:"N"`
	MCPServer       string `name:"mcp-server" placeholder:"FILE"`
	Name            string `placeholder:"NAME"`
	Worktree        bool
	Branch          string            `placeholder:"BRANCH"`
	Revision        string            `placeholder:"REV"`
	Machine         string            `placeholder:"TARGET"`
	Skill           []string          `sep:"none" placeholder:"NAME"`
	Attach          promptAttachments `sep:"none" placeholder:"FILE"`
	Args            []string          `arg:"" optional:"" passthrough:"partial"`
}

type promptAttachments attachFlags

func (a *promptAttachments) Decode(ctx *kong.DecodeContext) error {
	var path string
	if err := ctx.Scan.PopValueInto("attachment", &path); err != nil {
		return err
	}
	return (*attachFlags)(a).Set(path)
}

func parsePromptFlags(args []string, values *promptFlags) map[string]bool {
	ctx, err := newCLI("callosum", values, kong.NoDefaultHelp()).Parse(args)
	if err != nil { // Parser diagnostics may contain private arguments.
		return nil
	}
	return commandFlags(ctx)
}

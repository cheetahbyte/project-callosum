package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const integrationUsage = `Usage: callosum integration list
       callosum integration add ABSOLUTE_FILE
       callosum integration test SERVER
       callosum integration remove SERVER
       callosum integration assign SERVER ASSISTANT_ID
       callosum integration unassign SERVER ASSISTANT_ID`

type integrationServer struct {
	Server string `arg:""`
}
type integrationAssignment struct {
	Server      string `arg:""`
	AssistantID string `arg:""`
}

type integrationCLI struct {
	List struct{} `cmd:""`
	Add  struct {
		File string `arg:""`
	} `cmd:""`
	Test     integrationServer     `cmd:""`
	Remove   integrationServer     `cmd:""`
	Assign   integrationAssignment `cmd:""`
	Unassign integrationAssignment `cmd:""`
}

func integrationCommand(args []string, out, errOut io.Writer) int {
	var cli integrationCLI
	parsed, code := parseServiceSyntax(&cli, "callosum integration", integrationUsage, args, out, errOut)
	if parsed == nil {
		return code
	}
	action := parsed.Selected().Name
	var value, assistantID string
	switch action {
	case "add":
		value = cli.Add.File
	case "test":
		value = cli.Test.Server
	case "remove":
		value = cli.Remove.Server
	case "assign":
		value, assistantID = cli.Assign.Server, cli.Assign.AssistantID
	case "unassign":
		value, assistantID = cli.Unassign.Server, cli.Unassign.AssistantID
	}
	if blank(args[1:]) {
		return syntaxMisuse(errOut, integrationUsage)
	}
	if action == "add" && !filepath.IsAbs(value) {
		_, _ = fmt.Fprintln(errOut, "callosum: the MCP definition path must be absolute")
		return 2
	}

	timeout := inspectTimeout
	if action == "test" {
		// Allow the definition's maximum startup timeout and registry overhead.
		timeout += time.Minute
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	view, err := hostRuntime().Integrations(ctx, action, value, assistantID)
	if err != nil {
		// The runtime returns path- and payload-free errors for this API.
		return shown(err, errOut)
	}
	return writeJSON(view, out, errOut)
}

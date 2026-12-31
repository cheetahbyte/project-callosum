package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type integrationServer struct {
	Server string `arg:"" placeholder:"SERVER"`
}
type integrationAssignment struct {
	Server      string `arg:"" placeholder:"SERVER"`
	AssistantID string `arg:"" placeholder:"ASSISTANT_ID"`
}

type integrationCLI struct {
	List struct{} `cmd:""`
	Add  struct {
		File string `arg:"" placeholder:"ABSOLUTE_FILE"`
	} `cmd:""`
	Test     integrationServer     `cmd:""`
	Remove   integrationServer     `cmd:""`
	Assign   integrationAssignment `cmd:""`
	Unassign integrationAssignment `cmd:""`
}

func integrationCommand(args []string, out, errOut io.Writer) int {
	var cli integrationCLI
	parsed, code := parseCLI("callosum integration", &cli, args, out, errOut)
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
	if (action != "list" && strings.TrimSpace(value) == "") ||
		((action == "assign" || action == "unassign") && strings.TrimSpace(assistantID) == "") ||
		(action == "add" && !filepath.IsAbs(value)) {
		return syntaxMisuse(errOut, contextSyntax(parsed))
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

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

const integrationUsage = `Usage: callosum integration list
       callosum integration add ABSOLUTE_FILE
       callosum integration test SERVER
       callosum integration remove SERVER
       callosum integration assign SERVER ASSISTANT_ID
       callosum integration unassign SERVER ASSISTANT_ID

Manage the MCP server registry in CALLOSUM_HOME without a checkout.
Prints one versioned JSON object. Only test starts a server, to list its tools.`

func integrationCommand(args []string, out, errOut io.Writer) int {
	if slices.Equal(args, []string{"--help"}) || slices.Equal(args, []string{"-h"}) {
		return printText(out, integrationUsage)
	}
	arity := map[string]int{"list": 1, "add": 2, "test": 2, "remove": 2, "assign": 3, "unassign": 3}
	if len(args) == 0 || len(args) != arity[args[0]] || blank(args[1:]) {
		_, _ = fmt.Fprintln(errOut, integrationUsage)
		return 2
	}
	var value, assistantID string
	if len(args) > 1 {
		value = args[1]
	}
	if len(args) > 2 {
		assistantID = args[2]
	}
	if args[0] == "add" && !filepath.IsAbs(value) {
		_, _ = fmt.Fprintln(errOut, "callosum: the MCP definition path must be absolute")
		return 2
	}

	timeout := inspectTimeout
	if args[0] == "test" {
		// Allow the definition's maximum startup timeout and registry overhead.
		timeout += time.Minute
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	view, err := hostRuntime().Integrations(ctx, args[0], value, assistantID)
	if err != nil {
		// The runtime returns path- and payload-free errors for this API.
		return shown(err, errOut)
	}
	return writeJSON(view, out, errOut)
}

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

func memoryCommand(args []string, out, errOut io.Writer) int {
	rt := hostRuntime()
	var result string
	var err error
	switch {
	case args[0] == "migrate-memory" && len(args) == 1:
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		var n int
		n, err = rt.MigrateMemory(ctx)
		result = fmt.Sprintf("migrated=%d", n)
	case args[0] == "memory-path" && len(args) == 2 && !blank(args[1:]) && !strings.HasPrefix(args[1], "-"):
		ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
		defer cancel()
		result, err = rt.MemoryPath(ctx, args[1])
	default:
		_, _ = fmt.Fprintln(errOut, assistantUsage)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	if _, err := fmt.Fprintln(out, result); err != nil {
		return 1
	}
	return 0
}

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func migrateFilesCommand(out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	n, err := hostRuntime().MigrateAssistantFiles(ctx)
	return printMemoryResult(fmt.Sprintf("migrated=%d", n), err, out, errOut)
}

func memoryPathCommand(name string, out, errOut io.Writer) int {
	rt := hostRuntime()
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return printMemoryResult("", err, out, errOut)
	}
	path, err := rt.MemoryPath(ctx, a.ID)
	return printMemoryResult(path, err, out, errOut)
}

func printMemoryResult(result string, err error, out, errOut io.Writer) int {
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	}
	return printText(out, result)
}

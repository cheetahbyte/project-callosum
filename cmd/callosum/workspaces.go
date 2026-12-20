package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"
)

// createTimeout bounds checking out a large repository.
const createTimeout = 5 * time.Minute

// workspaceCommand runs "callosum workspace create [--revision REV]": the
// runtime creates a second checkout of this directory's repository, and the
// command prints it as one JSON object and a newline, for a program such as
// the desktop app. A failure writes nothing to out.
func workspaceCommand(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum workspace create", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	revision := flags.String("revision", "", "")
	if len(args) == 0 || args[0] != "create" || flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		_, _ = fmt.Fprintln(errOut, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	view, err := hostRuntime().CreateWorkspace(ctx, *revision)
	if err == nil {
		var data []byte
		if data, err = json.Marshal(view); err == nil {
			if _, werr := out.Write(append(data, '\n')); werr != nil {
				err = errWrite
			}
		}
	}
	return shown(err, errOut)
}

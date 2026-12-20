// Command callosum-review prints the uncommitted changes of a Git checkout
// as JSON for review in the desktop client. It never modifies the checkout.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/review"
)

const usage = `Usage: callosum-review --cwd PATH [--untracked] [--timeout 30s]

Prints {root, head, branch, files: [{path, status, diff, truncated}]} as
JSON for the checkout containing PATH. Untracked files are listed without
contents unless --untracked is given.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("callosum-review", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cwd := fs.String("cwd", "", "checkout directory")
	untracked := fs.Bool("untracked", false, "include untracked file contents")
	timeout := fs.Duration("timeout", 30*time.Second, "time limit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = io.WriteString(stdout, usage)
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "callosum-review: %v\n%s", err, usage)
		return 2
	}
	if *cwd == "" || fs.NArg() > 0 || *timeout <= 0 {
		_, _ = io.WriteString(stderr, usage)
		return 2
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	rep, err := review.Inspect(ctx, *cwd, review.Options{Untracked: *untracked})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "callosum-review: %v\n", err)
		return 1
	}
	data, err := json.Marshal(rep)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "callosum-review: %v\n", err)
		return 1
	}
	if _, err := stdout.Write(append(data, '\n')); err != nil {
		return 1
	}
	return 0
}

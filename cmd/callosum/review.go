package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/review"
)

func reviewCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		Cwd       string `required:"" placeholder:"PATH"`
		Untracked bool
		Timeout   time.Duration `default:"30s" placeholder:"DURATION"`
	}
	parsed, code := parseCLI("callosum review", &cli, args, out, errOut)
	if parsed == nil {
		return code
	}
	if cli.Cwd == "" || cli.Timeout <= 0 {
		return syntaxMisuse(errOut, contextSyntax(parsed))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, cli.Timeout)
	defer cancel()
	report, err := review.Inspect(ctx, cli.Cwd, review.Options{Untracked: cli.Untracked})
	if err == nil {
		err = json.NewEncoder(out).Encode(report)
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	return 0
}

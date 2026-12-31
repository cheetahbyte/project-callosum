package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/alecthomas/kong"
)

// parseServiceSyntax never reports Kong errors: they can contain private arguments.
func parseServiceSyntax(model any, name, usage string, args []string, out, errOut io.Writer) (*kong.Context, int) {
	helped := false
	parser, err := kong.New(model, kong.Name(name), kong.Writers(io.Discard, io.Discard), kong.Exit(func(int) {}), kong.Help(func(_ kong.HelpOptions, ctx *kong.Context) error {
		helped = true
		if selected := ctx.Selected(); selected != nil {
			prefix := selected.FullPath()
			var lines []string
			for _, line := range strings.Split(usage, "\n") {
				line = strings.TrimSpace(strings.TrimPrefix(line, "Usage:"))
				if line == prefix || strings.HasPrefix(line, prefix+" ") {
					lines = append(lines, line)
				}
			}
			if len(lines) > 0 {
				return writeSyntax(out, "Usage: "+strings.Join(lines, "\n       "))
			}
		}
		return writeSyntax(out, usage)
	}))
	if err != nil {
		panic(err)
	}
	ctx, err := parser.Parse(args)
	switch {
	case helped:
		// Kong may continue validation after the help hook returns.
		return nil, 0
	case err != nil:
		return nil, syntaxMisuse(errOut, usage)
	default:
		return ctx, 0
	}
}

func writeSyntax(out io.Writer, usage string) error {
	_, err := fmt.Fprintln(out, usage)
	return err
}

func syntaxMisuse(errOut io.Writer, usage string) int {
	_, _ = fmt.Fprintln(errOut, usage)
	return 2
}
func commandFlags(ctx *kong.Context) map[string]bool {
	set := map[string]bool{}
	for _, path := range ctx.Path {
		if path.Flag != nil {
			set[path.Flag.Name] = true
		}
	}
	return set
}

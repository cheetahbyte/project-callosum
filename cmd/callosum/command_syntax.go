package main

import (
	"fmt"
	"io"
	"strconv"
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

// Normalize only the flag prefix: stop at the first positional, accept single
// dashes, and consume flag-like values (including --) for non-booleans.
func splitFlagPrefix(flags []*kong.Flag, args []string) (prefix, rest []string, separated, help, ok bool) {
	byName := make(map[string]*kong.Flag, len(flags))
	for _, f := range flags {
		byName[f.Name] = f
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return prefix, args[i+1:], true, false, true
		}
		if len(arg) < 2 || arg[0] != '-' {
			return prefix, args[i:], false, false, true
		}
		name, value, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if name == "h" || name == "help" {
			return prefix, args[i:], false, true, true
		}
		f := byName[name]
		if f == nil {
			return nil, nil, false, false, false
		}
		if !f.IsBool() && !inline {
			i++
			if i == len(args) {
				return nil, nil, false, false, false
			}
			value, inline = args[i], true
		}
		token, valid := flagToken(f, value, inline)
		if !valid {
			return nil, nil, false, false, false
		}
		prefix = append(prefix, token)
	}
	return prefix, nil, false, false, true
}

func flagToken(flag *kong.Flag, value string, hasValue bool) (string, bool) {
	token := "--" + flag.Name
	if !hasValue {
		return token, true
	}
	switch {
	case flag.IsBool():
		b, err := strconv.ParseBool(value)
		if err != nil {
			return "", false
		}
		value = strconv.FormatBool(b)
	case flag.Name == "limit":
		n, err := strconv.ParseInt(value, 0, strconv.IntSize)
		if err != nil {
			return "", false
		}
		value = strconv.FormatInt(n, 10)
	}
	return token + "=" + value, true
}

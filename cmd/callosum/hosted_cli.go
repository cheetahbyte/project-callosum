package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/alecthomas/kong"
)

var errHostHelp = errors.New("host help")

func parseHostCLI(name string, grammar any, args []string, out, errOut io.Writer) (*kong.Context, int) {
	parser, err := kong.New(grammar, kong.Name(name), kong.Writers(io.Discard, io.Discard), kong.Help(func(_ kong.HelpOptions, _ *kong.Context) error {
		return errHostHelp
	}))
	if err != nil {
		panic(err)
	}
	ctx, err := parser.Parse(args)
	if err == nil {
		return ctx, 0
	}
	var parseErr *kong.ParseError
	if errors.As(err, &parseErr) {
		ctx = parseErr.Context
	}
	node := parser.Model.Node
	if ctx != nil && ctx.Selected() != nil {
		node = ctx.Selected()
	}
	syntax := hostSyntax(name, node)
	if errors.Is(err, errHostHelp) {
		if node.Name == "manage" {
			syntax += "\n" + hostManageActions
		}
		return nil, printText(out, syntax)
	}
	return nil, hostSyntaxError(errOut, syntax)
}

func hostSyntaxError(errOut io.Writer, syntax string) int {
	_, _ = fmt.Fprintln(errOut, syntax)
	return 2
}

func hostSyntax(name string, node *kong.Node) string {
	if node.Name == "manage" {
		return hostManageSyntax
	}
	if name == "callosum host soma" && node.Name == "use" {
		return "Usage: callosum host soma --credential-file FILE use [--effort E] UPSTREAM MODEL\n       callosum host soma --credential-file FILE use --account-default"
	}
	parts := []string{"Usage:", name}
	var path []*kong.Node
	for current := node; current != nil; current = current.Parent {
		path = append(path, current)
	}
	for i := len(path) - 1; i >= 0; i-- {
		current := path[i]
		if current.Parent != nil {
			parts = append(parts, current.Name)
		}
		for _, flag := range current.Flags {
			if flag.Name == "help" {
				continue
			}
			part := "--" + flag.Name
			if !flag.IsBool() {
				part += " " + flag.FormatPlaceHolder()
			}
			if flag.IsCumulative() {
				part = "[" + part + "]..."
			} else if !flag.Required {
				part = "[" + part + "]"
			}
			parts = append(parts, part)
		}
	}
	if len(node.Children) > 0 {
		commands := make([]string, 0, len(node.Children))
		for _, child := range node.Children {
			commands = append(commands, child.Name)
		}
		parts = append(parts, strings.Join(commands, "|"))
	}
	for _, arg := range node.Positional {
		part := strings.ToUpper(strings.ReplaceAll(arg.Name, "-", "_"))
		if !arg.Required {
			part = "[" + part + "]"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func hostFlags(ctx *kong.Context) map[string]bool {
	set := map[string]bool{}
	for _, step := range ctx.Path {
		if step.Flag != nil {
			set[step.Flag.Name] = true
		}
	}
	return set
}

func hostBlankFlag(ctx *kong.Context) bool {
	for _, step := range ctx.Path {
		if step.Flag != nil {
			if value, ok := ctx.FlagValue(step.Flag).(string); ok && strings.TrimSpace(value) == "" {
				return true
			}
		}
	}
	return false
}

func hostContextSyntax(ctx *kong.Context) string {
	node := ctx.Selected()
	if node == nil {
		node = ctx.Model.Node
	}
	return hostSyntax(ctx.Model.Name, node)
}

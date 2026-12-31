package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/alecthomas/kong"
)

type modelFlags struct {
	Upstream string `placeholder:"U"`
	Model    string `placeholder:"M"`
	Effort   string `placeholder:"E"`
}
type runFlags struct {
	RequestID string        `name:"request-id" placeholder:"ID"`
	Timeout   time.Duration `placeholder:"DURATION"`
}

var errCLIHelp = errors.New("help requested")

func newCLI(name string, grammar any, options ...kong.Option) *kong.Kong {
	options = append(options, kong.Name(name), kong.Writers(io.Discard, io.Discard), kong.Help(func(kong.HelpOptions, *kong.Context) error { return errCLIHelp }))
	parser, err := kong.New(grammar, options...)
	if err != nil {
		panic(err)
	}
	return parser
}

// Kong errors may contain private arguments. Only print the static grammar.
func parseCLI(name string, grammar any, args []string, out, errOut io.Writer) (*kong.Context, int) {
	parser := newCLI(name, grammar)
	ctx, err := parser.Parse(args)
	if err == nil {
		return ctx, 0
	}
	node := parser.Model.Node
	var parseErr *kong.ParseError
	if errors.As(err, &parseErr) && parseErr.Context != nil {
		ctx = parseErr.Context
	}
	if ctx != nil && ctx.Selected() != nil {
		node = ctx.Selected()
	}
	syntax := commandSyntax(node)
	if errors.Is(err, errCLIHelp) {
		if node.Help != "" {
			syntax += "\n" + node.Help
		}
		return nil, printText(out, syntax)
	}
	return nil, syntaxMisuse(errOut, syntax)
}

func contextSyntax(ctx *kong.Context) string {
	if selected := ctx.Selected(); selected != nil {
		return commandSyntax(selected)
	}
	return commandSyntax(ctx.Model.Node)
}

func commandSyntax(node *kong.Node) string {
	var lines []string
	var visit func(*kong.Node)
	visit = func(n *kong.Node) {
		if len(n.Children) == 0 {
			lines = append(lines, syntaxLine(n))
			return
		}
		for _, child := range n.Children {
			if !child.Hidden {
				visit(child)
			}
		}
	}
	visit(node)
	return "Usage: " + strings.Join(lines, "\n       ")
}

func syntaxLine(node *kong.Node) string {
	var parts []string
	for current := node; current != nil; current = current.Parent {
		line := []string{current.Name}
		for _, flag := range current.Flags {
			if flag.Name == "help" || flag.Hidden {
				continue
			}
			label := "--" + flag.Name
			if !flag.IsBool() {
				label += " " + flag.FormatPlaceHolder()
			}
			line = append(line, argumentLabel(label, flag.Required, flag.IsCumulative()))
		}
		parts = append(line, parts...)
	}
	for _, arg := range node.Positional {
		label := arg.Tag.PlaceHolder
		if label == "" {
			label = strings.ToUpper(strings.ReplaceAll(arg.Name, "-", "_"))
		}
		parts = append(parts, argumentLabel(label, arg.Required, arg.IsCumulative()))
	}
	return strings.Join(parts, " ")
}
func argumentLabel(label string, required, repeated bool) string {
	if !required {
		label = "[" + label + "]"
	}
	if repeated {
		label += "..."
	}
	return label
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

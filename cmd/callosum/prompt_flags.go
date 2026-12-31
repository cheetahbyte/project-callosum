package main

import (
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/kong"
)

type promptFlags struct {
	Ephemeral       bool
	Timeout         time.Duration `placeholder:"DURATION"`
	MaxRequests     int           `placeholder:"N"`
	MaxCalls        int           `placeholder:"N"`
	RetainContext   bool
	RequestID       string `name:"request-id" placeholder:"ID"`
	MaxContextBytes int    `placeholder:"N"`
	MCPServer       string `name:"mcp-server" placeholder:"FILE"`
	Upstream        string `placeholder:"U"`
	Model           string `placeholder:"M"`
	Effort          string `placeholder:"E"`
	Name            string `placeholder:"NAME"`
	Worktree        bool
	Branch          string            `placeholder:"BRANCH"`
	Revision        string            `placeholder:"REV"`
	Machine         string            `placeholder:"TARGET"`
	Skill           []string          `sep:"none" placeholder:"NAME"`
	Attach          promptAttachments `sep:"none" placeholder:"FILE"`
}

type promptAttachments attachFlags

func (a *promptAttachments) Decode(ctx *kong.DecodeContext) error {
	var path string
	if err := ctx.Scan.PopValueInto("attachment", &path); err != nil {
		return err
	}
	return (*attachFlags)(a).Set(path)
}

func parsePromptFlags(args []string, values *promptFlags) (rest []string, set map[string]bool, separated, help, ok bool) {
	parser, err := kong.New(values, kong.Name("callosum"), kong.NoDefaultHelp(), kong.Writers(io.Discard, io.Discard))
	if err != nil {
		return nil, nil, false, false, false
	}
	prefix, rest, separated, help, ok := promptSeparator(parser.Model.Flags, args)
	if !ok {
		return nil, nil, false, false, false
	}
	ctx, err := parser.Parse(prefix)
	if err != nil { // Parser diagnostics may contain private arguments.
		return nil, nil, false, false, false
	}
	set = commandFlags(ctx)
	return rest, set, separated, help, true
}

// Normalize only the flag prefix: stop at the first positional, accept single
// dashes, and consume flag-like values (including --) for non-booleans.
func promptSeparator(flags []*kong.Flag, args []string) (prefix, rest []string, separated, help, ok bool) {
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
			return prefix, nil, false, true, true
		}
		f := byName[name]
		if f == nil {
			return nil, nil, false, false, false
		}
		if f.IsBool() {
			if !inline {
				prefix = append(prefix, "--"+name)
				continue
			}
			b, err := strconv.ParseBool(value)
			if err != nil {
				return nil, nil, false, false, false
			}
			value = strconv.FormatBool(b)
		} else if !inline {
			i++
			if i == len(args) {
				return nil, nil, false, false, false
			}
			value = args[i]
		}
		prefix = append(prefix, "--"+name+"="+value)
	}
	return prefix, nil, false, false, true
}

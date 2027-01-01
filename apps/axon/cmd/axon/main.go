package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/mermaid"
	"github.com/cheetahbyte/axon/internal/trace"
	"github.com/cheetahbyte/soma/pkg/soma"
)

// commands is filled from init() in this package's files. The entry under
// the empty name runs when no subcommand is given.
var commands = map[string]func(args []string) int{}

// usageArgs are the arguments shown after a command in the usage text.
var usageArgs = map[string]string{"mcp": "list | login <server>"}

var version = "dev"

const shortSHA = 7

func init() {
	soma.Program = "axon"
	soma.Version = version
	commands["version"] = func([]string) int {
		fmt.Println("axon", buildLabel())
		return 0
	}
}

// buildLabel is what follows "axon" where the build is shown: "@ <commit>",
// or "@ <version>" when the binary carries no commit, as with go run.
func buildLabel() string {
	if commit, _ := buildCommit(); commit != "" {
		return "@ " + short(commit)
	}
	return "@ " + version
}

// traceVersion is the service.version of exported spans: the short build
// commit, with -dirty for a modified tree, or version when there is none.
func traceVersion() string {
	commit, modified := buildCommit()
	if commit == "" {
		return version
	}
	if modified {
		return short(commit) + "-dirty"
	}
	return short(commit)
}

func main() {
	mermaid.RunHelper()
	resumeToken = takeResumeToken()
	trace.InitFromEnv(traceVersion())
	code := dispatch(os.Args[1:])
	if trace.DefaultExporter() != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = trace.Wait(ctx)
		cancel()
	}
	os.Exit(code)
}

func dispatch(args []string) int {
	name, rest := "", args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, rest = args[0], args[1:]
	}
	run, ok := commands[name]
	if !ok {
		if name != "" {
			fmt.Fprintf(os.Stderr, "axon: unknown command %q\n", name)
		}
		usage(os.Stderr)
		return 2
	}
	return run(rest)
}

func usage(w io.Writer) {
	names := make([]string, 0, len(commands))
	for name := range commands {
		if name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	_, _ = fmt.Fprintln(w, "usage: axon [command] [arguments]")
	_, _ = fmt.Fprintln(w, "commands:")
	for _, name := range names {
		_, _ = fmt.Fprintln(w, strings.TrimRight("  "+name+" "+usageArgs[name], " "))
	}
}

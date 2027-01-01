package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/cheetahbyte/axon/internal/mermaid"
)

// commands is filled from init() in this package's files. The entry under
// the empty name runs when no subcommand is given.
var commands = map[string]func(args []string) int{}

// usageArgs are the arguments shown after a command in the usage text.
var usageArgs = map[string]string{"mcp": "list | login <server>"}

var version = "dev"

const legacyNote = "belonged to Axon's native engine, which this version does not include; use a legacy Axon binary for it"

var legacyCommands = map[string]string{
	"ask":    legacyNote + ", or `callosum` to run one prompt",
	"attach": legacyNote,
	"guest":  legacyNote,
	"host":   legacyNote,
	"rpc":    legacyNote,
	"login":  "is not needed: Callosum holds the model connection; run `callosum soma connect`",
	"update": "is not available; update Axon the way you installed it",
}

const shortSHA = 7

func init() {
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

func main() {
	mermaid.RunHelper()
	resumeToken = takeResumeToken()
	os.Exit(dispatch(os.Args[1:]))
}

func dispatch(args []string) int {
	name, rest := "", args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, rest = args[0], args[1:]
	}
	if note, ok := legacyCommands[name]; ok {
		fmt.Fprintf(os.Stderr, "axon: %s %s\n", name, note)
		return 2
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

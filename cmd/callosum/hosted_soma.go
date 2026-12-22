package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const hostSomaUsage = `Usage: callosum host soma --credential-file FILE status
       callosum host soma --credential-file FILE connect [ENDPOINT]
       callosum host soma --credential-file FILE cancel SIGN_IN_ID
       callosum host soma --credential-file FILE models
       callosum host soma --credential-file FILE use UPSTREAM MODEL

Connect a paired personal host to Soma. FILE is as for host assistant.
connect prints a code and the page to approve it on, as JSON, and returns;
the host waits for the approval. status shows how it went. Without ENDPOINT
the host keeps the one it uses. The Soma token stays on the host and is
never printed. use sets the default model, which models lists.`

// hostSomaCommand runs `callosum host soma ...` against a paired host. The
// sign-in belongs to the host; this prints what the host reports.
func hostSomaCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum host soma", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	file := flags.String("credential-file", "", "")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, hostSomaUsage)
	}
	pos := flags.Args()
	arity, known := map[string][2]int{"status": {1, 1}, "connect": {1, 2}, "cancel": {2, 2}, "models": {1, 1}, "use": {3, 3}}[flags.Arg(0)]
	if err != nil || strings.TrimSpace(*file) == "" || !known || len(pos) < arity[0] || len(pos) > arity[1] || blank(pos) {
		_, _ = fmt.Fprintln(errOut, hostSomaUsage)
		return 2
	}
	c, err := pairedClient(*file, in)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer c.CloseIdleConnections()
	h := hostedAssistants{c: c, out: out, errOut: errOut}
	switch pos[0] {
	case "models":
		return showHosted(h, c.Models)
	case "connect":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) { return c.SignInSoma(ctx, flags.Arg(1)) })
	case "cancel":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) { return c.CancelSomaSignIn(ctx, pos[1]) })
	case "use":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) { return c.ChooseSomaModel(ctx, pos[1], pos[2]) })
	}
	return showHosted(h, c.Soma)
}

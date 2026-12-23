package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const hostSomaUsage = `Usage: callosum host soma --credential-file FILE status
       callosum host soma --credential-file FILE connect [ENDPOINT]
       callosum host soma --credential-file FILE enroll KEY [CREDENTIAL_EXPIRES_AT]
       callosum host soma --credential-file FILE cancel SIGN_IN_ID
       callosum host soma --credential-file FILE models
       callosum host soma --credential-file FILE use [--effort E] UPSTREAM MODEL
       callosum host soma --credential-file FILE use --account-default
       callosum host soma --credential-file FILE disconnect

Connect a paired personal host to Soma. FILE is as for host assistant.
enroll starts delegated enrollment using the invitation's soma_key. Expiry
is in Unix seconds (default 0, durable). It prints only public enrollment data.
connect prints a code and the page to approve it on, as JSON, and returns;
the host waits for the approval. status shows how it went. Without ENDPOINT
the host keeps the one it uses. The Soma token is limited to inference,
stays on the host and is never printed. The host uses the default model of
your Soma account unless use sets another, which models lists. disconnect
revokes only this host's token. For this computer, see: callosum soma --help.`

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
	r, ok := parseSoma(flags.Args(), map[string][2]int{"status": {0, 0}, "connect": {0, 1}, "enroll": {1, 2}, "cancel": {1, 1}, "models": {0, 0}, "disconnect": {0, 0}})
	if err != nil || strings.TrimSpace(*file) == "" || !ok {
		_, _ = fmt.Fprintln(errOut, hostSomaUsage)
		return 2
	}
	var expiry int64
	if r.sub == "enroll" {
		if len(r.args) == 2 {
			expiry, err = strconv.ParseInt(r.args[1], 10, 64)
		}
		if err != nil || expiry < 0 || !inference.CheckThumbprint(r.args[0]) {
			_, _ = fmt.Fprintln(errOut, hostSomaUsage)
			return 2
		}
	}
	c, err := pairedClient(*file, in)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer c.CloseIdleConnections()
	h := hostedAssistants{c: c, out: out, errOut: errOut}
	switch r.sub {
	case "enroll":
		return enrollHostSoma(h, r.args[0], expiry)
	case "models":
		return showHosted(h, c.Models)
	case "connect":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) {
			return c.SignInSoma(ctx, strings.Join(r.args, ""))
		})
	case "cancel":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) { return c.CancelSomaSignIn(ctx, r.args[0]) })
	case "use":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) {
			return c.ChooseSomaModel(ctx, r.upstream, r.model, r.effort)
		})
	case "disconnect":
		return showHosted(h, c.DisconnectSoma)
	}
	return showHosted(h, c.Soma)
}

func enrollHostSoma(h hostedAssistants, key string, expiry int64) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	enrollment, err := h.c.EnrollSoma(ctx, key, expiry)
	switch {
	case errors.Is(err, client.ErrSomaEnrollmentUnavailable):
		_, _ = fmt.Fprintln(h.errOut, "callosum:", client.ErrSomaEnrollmentUnavailable)
		return 3
	case errors.Is(err, client.ErrSomaKeyMismatch):
		_, _ = fmt.Fprintln(h.errOut, "callosum:", client.ErrSomaKeyMismatch)
		return 4
	case err != nil:
		// Do not echo arbitrary error text from a remote peer.
		_, _ = fmt.Fprintln(h.errOut, "callosum: could not start delegated Soma enrollment; check host status before retrying")
		return 1
	default:
		return writeJSON(enrollment, h.out, h.errOut)
	}
}

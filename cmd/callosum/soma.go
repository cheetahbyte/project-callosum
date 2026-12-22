package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const somaUsage = `Usage: callosum soma [--json] status
       callosum soma [--json] connect [ENDPOINT]
       callosum soma [--json] models
       callosum soma [--json] use [--effort E] UPSTREAM MODEL
       callosum soma [--json] use --account-default
       callosum soma [--json] disconnect

Connect Callosum on this computer to your Soma account. It needs no running
host. connect prints a page to approve and waits until you did; Ctrl-C
cancels. Without ENDPOINT it uses the address already in use. The token is
limited to inference, stays in CALLOSUM_HOME and is never printed. New work
uses your Soma account's default model and effort unless use, a flag, the
environment or a settings file chooses others. disconnect revokes only this
computer's token. For a paired host, see: callosum host soma --help.`

// somaRequest is a parsed soma command line, local or for a paired host.
type somaRequest struct {
	sub                     string
	args                    []string
	upstream, model, effort string // of use; all "" to follow the account
}

// parseSoma parses SUBCOMMAND ... of both soma commands.
func parseSoma(args []string, arity map[string][2]int) (r somaRequest, ok bool) {
	if len(args) == 0 {
		return r, false
	}
	r.sub, r.args = args[0], args[1:]
	if r.sub == "use" {
		flags := flag.NewFlagSet("use", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		account := flags.Bool("account-default", false, "")
		flags.StringVar(&r.effort, "effort", "", "")
		err := flags.Parse(r.args)
		chosen := false
		flags.Visit(func(f *flag.Flag) { chosen = chosen || f.Name == "effort" })
		r.args = flags.Args()
		switch {
		case err != nil, chosen && strings.TrimSpace(r.effort) == "":
			return r, false
		case *account:
			return r, !chosen && len(r.args) == 0
		case len(r.args) != 2 || blank(r.args):
			return r, false
		}
		r.upstream, r.model = r.args[0], r.args[1]
		return r, true
	}
	limits, known := arity[r.sub]
	return r, known && len(r.args) >= limits[0] && len(r.args) <= limits[1] && !blank(r.args)
}

// somaCommand runs `callosum soma ...` on this computer's own runtime. The
// runtime owns the sign-in; this process only stays until it ended.
func somaCommand(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum soma", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	asJSON := flags.Bool("json", false, "")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, somaUsage)
	}
	r, ok := parseSoma(flags.Args(), map[string][2]int{"status": {0, 0}, "connect": {0, 1}, "models": {0, 0}, "disconnect": {0, 0}})
	if err != nil || !ok {
		_, _ = fmt.Fprintln(errOut, somaUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rt := hostRuntime()
	s := localSoma{c: rt.OpenSomaConnector(), asJSON: *asJSON, out: out, errOut: errOut}
	defer s.c.Close()
	switch r.sub {
	case "connect":
		return s.connect(ctx, strings.Join(r.args, ""))
	case "models":
		return s.models(rt.ModelCatalog(ctx))
	case "use":
		save, err := s.c.ChooseModel(ctx, r.upstream, r.model, r.effort)
		if err == nil {
			err = save()
		}
		if err != nil {
			return s.failed(err)
		}
	case "disconnect":
		revoke, err := s.c.Disconnect()
		if err != nil {
			return s.failed(err)
		}
		message := revoke(ctx)
		status := s.c.Status(ctx)
		if message != "" {
			status.Message = message
		}
		return s.show(status)
	}
	return s.show(s.c.Status(ctx))
}

type localSoma struct {
	c           *runtime.SomaConnector
	asJSON      bool
	out, errOut io.Writer
}

func (s localSoma) failed(err error) int {
	_, _ = fmt.Fprintln(s.errOut, "callosum:", errText(err))
	return 1
}

// connect shows the code, then how the sign-in ended: as JSON, one status
// per line. Interrupting it cancels the sign-in.
func (s localSoma) connect(ctx context.Context, endpoint string) int {
	ready, err := s.c.SignIn(endpoint, "")
	if err != nil {
		return s.failed(err)
	}
	select {
	case <-ready:
	case <-ctx.Done():
	}
	status := s.c.Status(ctx)
	if status.SignIn.State == runtime.SignInPending {
		if code := s.showPending(status); code != 0 {
			return code // Closing the connector cancels a sign-in nobody can see.
		}
	}
	s.c.Await(ctx)
	if ctx.Err() != nil {
		s.c.Cancel(status.SignIn.ID)
		s.c.Close() // discards a token that was just issued before anything else can end this process
	}
	// The interrupt ends the wait, not the report about it.
	status = s.c.Status(context.WithoutCancel(ctx))
	if s.asJSON {
		if code := s.show(status); code != 0 {
			return code
		}
	}
	switch state := status.SignIn.State; {
	case state == runtime.SignInConnected && s.asJSON:
		return 0
	case state == runtime.SignInConnected:
		return s.show(status)
	case ctx.Err() != nil:
		_, _ = fmt.Fprintln(s.errOut, "callosum: sign-in cancelled; nothing was changed")
		return 130
	case status.SignIn.Message != "":
		_, _ = fmt.Fprintln(s.errOut, "callosum:", status.SignIn.Message)
	default:
		_, _ = fmt.Fprintf(s.errOut, "callosum: the sign-in ended: %s\n", state)
	}
	return 1
}

func (s localSoma) showPending(status runtime.SomaStatus) int {
	if s.asJSON {
		return s.show(status)
	}
	in := status.SignIn
	if in.VerificationURLComplete != "" {
		return printText(s.out, fmt.Sprintf("Open %s\nSign in, check that it shows the code %s, then select Approve.\nWaiting for approval. Ctrl-C cancels.", in.VerificationURLComplete, in.UserCode))
	}
	return printText(s.out, fmt.Sprintf("Open %s\nSign in, enter the code %s, then approve.\nWaiting for approval. Ctrl-C cancels.", in.VerificationURL, in.UserCode))
}

func (s localSoma) show(status runtime.SomaStatus) int {
	if s.asJSON {
		return writeJSON(status, s.out, s.errOut)
	}
	return printText(s.out, somaText(status))
}

// somaText describes status. Not being connected is an ordinary state.
func somaText(s runtime.SomaStatus) string {
	var b strings.Builder
	account := ""
	if s.User != "" {
		account = " as " + s.User
	}
	switch s.State {
	case runtime.SomaMissing:
		b.WriteString("Not connected to Soma. To run agents on this computer: callosum soma connect ENDPOINT")
	case runtime.SomaReady:
		_, _ = fmt.Fprintf(&b, "Connected to %s%s", s.Endpoint, account)
	case runtime.SomaRejected:
		_, _ = fmt.Fprintf(&b, "%s no longer accepts this connection. Reconnect with: callosum soma connect", s.Endpoint)
	case runtime.SomaUnavailable, runtime.SomaUnchecked:
		_, _ = fmt.Fprintf(&b, "The connection to %s could not be checked", s.Endpoint)
	}
	if s.Source == runtime.SomaSourceManual {
		b.WriteString("\nConfigured by the environment or a settings file")
	}
	if s.Access == runtime.SomaAccessFull {
		b.WriteString("\nThis connection has full account access. Run callosum soma connect to replace it with one limited to inference, then revoke the old one in Soma.")
	}
	if s.State != runtime.SomaMissing {
		if s.Model == "" {
			b.WriteString("\nmodel: none; choose a default in your Soma account or with: callosum soma use UPSTREAM MODEL")
		} else {
			_, _ = fmt.Fprintf(&b, "\nmodel: %s/%s (%s)", s.Upstream, s.Model, somaSource(s.ModelSource))
		}
		_, _ = fmt.Fprintf(&b, "\neffort: %s (%s)", s.Effort, somaSource(s.EffortSource))
	}
	if s.Message != "" {
		b.WriteString("\n" + s.Message)
	}
	return b.String()
}

func somaSource(source string) string {
	switch source {
	case "account":
		return "your Soma account's default"
	case "connection":
		return "chosen for this computer"
	case "env":
		return "environment"
	case "project", "user":
		return source + " settings file"
	}
	return source
}

func (s localSoma) models(catalog runtime.ModelCatalog) int {
	if s.asJSON {
		return writeJSON(catalog, s.out, s.errOut)
	}
	if catalog.Error != "" {
		_, _ = fmt.Fprintln(s.errOut, "callosum:", catalog.Error)
		return 1
	}
	for _, f := range catalog.Failures {
		_, _ = fmt.Fprintf(s.errOut, "callosum: %s: %s\n", f.Upstream, f.Message)
	}
	for _, m := range catalog.Models {
		if _, err := fmt.Fprintf(s.out, "%s %s efforts=%s\n", m.Upstream, m.ID, strings.Join(m.Efforts, ",")); err != nil {
			return 1
		}
	}
	return 0
}

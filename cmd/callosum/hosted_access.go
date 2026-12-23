package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/platformkeys"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const hostAccessUsage = `Usage: callosum host serve [--socket PATH] [--listen HOST:PORT [--tls-cert PATH --tls-key PATH]] [--soma-issuer URL --soma-account USER [--soma-request-signing]]
       callosum host pair [--socket PATH] NAME
       callosum host list [--socket PATH]
       callosum host revoke [--socket PATH] NAME

Network serving is opt-in and uses pinned TLS. Only the Unix socket can
administer clients. Pair writes a secret enrollment once to stdout; keep
it secure. No command takes the enrollment or token as an argument.
Delegated Soma enrollment requires an issuer, an account and protected Soma key custody.
Use --soma-request-signing for a Soma HTTPS proxy configured for request signing.`

func hostAccessCommand(sub string, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum host "+sub, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	socket := flags.String("socket", "", "")
	var cfg hosted.RemoteConfig
	var issuer, account string
	var requestSigning bool
	if sub == "serve" {
		flags.StringVar(&cfg.Address, "listen", "", "")
		flags.StringVar(&cfg.CertPath, "tls-cert", "", "")
		flags.StringVar(&cfg.KeyPath, "tls-key", "", "")
		flags.StringVar(&issuer, "soma-issuer", "", "")
		flags.StringVar(&account, "soma-account", "", "")
		flags.BoolVar(&requestSigning, "soma-request-signing", false, "")
	}
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(out, hostAccessUsage)
		return 0
	}
	if err != nil || !validAccessFlags(flags, sub) {
		_, _ = fmt.Fprintln(errOut, hostAccessUsage)
		return 2
	}
	var delegation *runtime.SomaDelegation
	if issuer != "" || account != "" || requestSigning {
		if !strings.HasPrefix(issuer, "https://") || inference.CheckEndpoint(issuer) != nil || strings.TrimSpace(account) == "" {
			_, _ = fmt.Fprintln(errOut, "callosum: --soma-issuer must be an https URL and must be paired with a non-empty --soma-account; delegated enrollment requires protected Soma key custody")
			return 2
		}
		if requestSigning && inference.CheckRequestSigningEndpoint(issuer) != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: --soma-request-signing requires --soma-issuer to be an https origin without a path")
			return 2
		}
		keys, custodyErr := platformkeys.New()
		if custodyErr != nil {
			_, _ = fmt.Fprintln(errOut, "callosum:", custodyErr)
			return 1
		}
		delegation = &runtime.SomaDelegation{Issuer: issuer, Account: strings.TrimSpace(account), Keys: keys, RequestSigning: requestSigning}
	}
	rt := hostRuntimeWithDelegation(delegation)
	path, err := socketPath(rt, *socket)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	if sub != "serve" {
		c := client.New(path)
		defer c.CloseIdleConnections()
		return runHostAdmin(c, sub, flags.Arg(0), out, errOut)
	}
	var remoteCfg *hosted.RemoteConfig
	if cfg.Address != "" {
		remoteCfg = &cfg
	}
	return serveHost(rt, path, remoteCfg, errOut)
}

func validAccessFlags(flags *flag.FlagSet, sub string) bool {
	want := 0
	if sub == "pair" || sub == "revoke" {
		want = 1
	}
	if flags.NArg() != want || (want == 1 && strings.TrimSpace(flags.Arg(0)) == "") {
		return false
	}
	set := map[string]bool{}
	valid := true
	flags.Visit(func(f *flag.Flag) {
		set[f.Name] = true
		valid = valid && strings.TrimSpace(f.Value.String()) != ""
	})
	return valid && set["tls-cert"] == set["tls-key"] && (!set["tls-cert"] || set["listen"])
}

func runHostAdmin(c *client.Client, sub, name string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	switch sub {
	case "pair":
		enrollment, err := c.PairClient(ctx, name)
		if err != nil {
			return hostAdminError(errOut, sub, err)
		}
		if err := json.NewEncoder(out).Encode(enrollment); err != nil {
			_, _ = fmt.Fprintln(errOut, "callosum: cannot write enrollment; revoke the new credential before pairing under another name")
			return 1
		}
	case "revoke":
		if err := c.RevokeClient(ctx, name); err != nil {
			return hostAdminError(errOut, sub, err)
		}
		_, _ = fmt.Fprintf(out, "revoked %s\n", name)
	case "list":
		credentials, err := c.ListClients(ctx)
		if err != nil {
			return hostAdminError(errOut, sub, err)
		}
		for _, credential := range credentials {
			state := "active"
			if credential.Revoked() {
				state = "revoked"
			}
			_, _ = fmt.Fprintf(out, "%s\t%s\n", credential.Name, state)
		}
	}
	return 0
}

func hostAdminError(out io.Writer, sub string, err error) int {
	var refused *client.Error
	switch {
	case errors.Is(err, client.ErrUnavailable):
		_, _ = fmt.Fprintln(out, "callosum: no host is serving the socket; start one with callosum host serve --listen HOST:PORT")
	case errors.As(err, &refused) && refused.Status == http.StatusNotFound && refused.Message == "no such endpoint":
		_, _ = fmt.Fprintln(out, "callosum: remote access is not enabled on this host; use callosum host serve --listen HOST:PORT")
	case errors.As(err, &refused):
		_, _ = fmt.Fprintln(out, "callosum:", refused.Message)
	case sub == "pair":
		_, _ = fmt.Fprintln(out, "callosum: pairing outcome unknown; list clients and revoke the credential if it was created")
	default:
		_, _ = fmt.Fprintf(out, "callosum: could not %s; check the running host and socket\n", sub)
	}
	return 1
}

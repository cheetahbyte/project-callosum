package main

import (
	"context"
	"encoding/json"
	"errors"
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

func hostAccessCommand(sub string, args []string, out, errOut io.Writer) int {
	var serve struct {
		Socket             string `placeholder:"PATH"`
		Listen             string `placeholder:"HOST:PORT"`
		TLSCert            string `placeholder:"PATH"`
		TLSKey             string `placeholder:"PATH"`
		SomaIssuer         string `placeholder:"URL"`
		SomaAccount        string `placeholder:"USER"`
		SomaRequestSigning bool
	}
	var named struct {
		Socket string `placeholder:"PATH"`
		Name   string `arg:""`
	}
	var list struct {
		Socket string `placeholder:"PATH"`
	}
	var grammar any
	var socket *string
	switch sub {
	case "serve":
		grammar, socket = &serve, &serve.Socket
	case "list":
		grammar, socket = &list, &list.Socket
	default:
		grammar, socket = &named, &named.Socket
	}
	ctx, code := parseHostCLI("callosum host "+sub, grammar, args, out, errOut)
	if ctx == nil {
		return code
	}
	set := commandFlags(ctx)
	issuer, account, requestSigning := serve.SomaIssuer, serve.SomaAccount, serve.SomaRequestSigning
	if set["socket"] && strings.TrimSpace(*socket) == "" ||
		(sub == "pair" || sub == "revoke") && strings.TrimSpace(named.Name) == "" ||
		set["listen"] && strings.TrimSpace(serve.Listen) == "" ||
		set["tls-cert"] != set["tls-key"] ||
		set["tls-cert"] && (!set["listen"] || strings.TrimSpace(serve.TLSCert) == "" || strings.TrimSpace(serve.TLSKey) == "") {
		return syntaxMisuse(errOut, hostContextSyntax(ctx))
	}
	cfg := hosted.RemoteConfig{Address: serve.Listen, CertPath: serve.TLSCert, KeyPath: serve.TLSKey}
	var delegation *runtime.SomaDelegation
	if set["soma-issuer"] || set["soma-account"] || requestSigning {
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
		return runHostAdmin(c, sub, named.Name, out, errOut)
	}
	var remoteCfg *hosted.RemoteConfig
	if cfg.Address != "" {
		remoteCfg = &cfg
	}
	return serveHost(rt, path, remoteCfg, errOut)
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

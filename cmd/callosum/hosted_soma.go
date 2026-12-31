package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type hostedSomaCLI struct {
	CredentialFile string   `required:"" placeholder:"FILE"`
	Status         struct{} `cmd:""`
	Models         struct{} `cmd:""`
	Disconnect     struct{} `cmd:""`
	Connect        struct {
		Endpoint string `arg:"" optional:""`
	} `cmd:""`
	Enroll struct {
		Key                 string `arg:""`
		CredentialExpiresAt string `arg:"" optional:""`
	} `cmd:""`
	Cancel struct {
		SignInID string `arg:""`
	} `cmd:""`
	Use struct {
		AccountDefault bool
		Effort         string `placeholder:"E"`
		Upstream       string `arg:"" optional:""`
		Model          string `arg:"" optional:""`
	} `cmd:""`
}

// hostSomaCommand runs `callosum host soma ...` against a paired host. The
// sign-in belongs to the host; this prints what the host reports.
func hostSomaCommand(args []string, in io.Reader, out, errOut io.Writer) int {
	var cli hostedSomaCLI
	ctx, code := parseHostCLI("callosum host soma", &cli, args, out, errOut)
	if ctx == nil {
		return code
	}
	sub := ctx.Selected().Name
	bad := hostBlankFlag(ctx)
	var expiry int64
	switch sub {
	case "enroll":
		if ctx.Command() != "enroll <key>" {
			var err error
			expiry, err = strconv.ParseInt(cli.Enroll.CredentialExpiresAt, 10, 64)
			bad = bad || err != nil || expiry < 0
		}
		bad = bad || !inference.CheckThumbprint(cli.Enroll.Key)
	case "cancel":
		bad = bad || strings.TrimSpace(cli.Cancel.SignInID) == ""
	case "connect":
		bad = bad || ctx.Command() != "connect" && strings.TrimSpace(cli.Connect.Endpoint) == ""
	case "use":
		if cli.Use.AccountDefault {
			bad = bad || ctx.Command() != "use" || commandFlags(ctx)["effort"]
		} else {
			bad = bad || blank([]string{cli.Use.Upstream, cli.Use.Model})
		}
	}
	if bad {
		return syntaxMisuse(errOut, hostContextSyntax(ctx))
	}
	c, err := pairedClient(cli.CredentialFile, in)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer c.CloseIdleConnections()
	h := hostedAssistants{c: c, out: out, errOut: errOut}
	switch sub {
	case "enroll":
		return enrollHostSoma(h, cli.Enroll.Key, expiry)
	case "models":
		return showHosted(h, c.Models)
	case "connect":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) {
			return c.SignInSoma(ctx, cli.Connect.Endpoint)
		})
	case "cancel":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) {
			return c.CancelSomaSignIn(ctx, cli.Cancel.SignInID)
		})
	case "use":
		return showHosted(h, func(ctx context.Context) (runtime.SomaStatus, error) {
			return c.ChooseSomaModel(ctx, cli.Use.Upstream, cli.Use.Model, cli.Use.Effort)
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

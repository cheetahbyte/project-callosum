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

	"github.com/cheetahbyte/project-callosum/internal/managed"
)

const serverUsage = `Usage: callosum server init --address TAILSCALE_IP [--first-port 8443]
       callosum server user add NAME
       callosum server status
       callosum server invite NAME DEVICE
       callosum server hub install NAME --listen IP:PORT
       callosum server hub invite NAME DEVICE
       callosum server hub status|computers|restart|uninstall NAME
       callosum server hub list

Provision separate personal runtimes on a Linux machine with systemd. All
but the status commands need root. init records this machine's Tailscale address and
starts nothing. user add creates a system account, private directories, a
credentials file and a service on its own port, then starts it; repeat it to
finish an interrupted attempt. Nothing existing is replaced or deleted.
status shows each service as ready, starting, retrying, stopped, failed,
missing or incomplete. invite writes one secret, single-use invitation for a
ready runtime to stdout.

hub manages the Computer hub of an existing user: a second service, run by
the same account, that the person's Computers connect to. It needs
callosum-computer installed next to callosum. install starts the hub now and
at boot; repeat it to finish an interrupted attempt. invite writes one
secret, single-use pairing token for a Computer to stdout. restart
invalidates unused tokens. uninstall keeps the pairings. A service
definition that callosum would not have written is never changed. hub status
and hub list do not need root. See docs/managed-hosting.md.`

// managedInstallation is replaced only by tests.
var managedInstallation = managed.System

// serverCommand runs `callosum server ...`. Package managed owns
// provisioning; this function only parses and renders.
func serverCommand(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		return serverMisuse(errOut)
	}
	sub := args[0]
	if sub == "--help" || sub == "-h" {
		return printText(out, serverUsage)
	}
	if sub == "hub" {
		return serverHubCommand(args[1:], out, errOut)
	}
	flags := flag.NewFlagSet("callosum server", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	var address string
	var firstPort int
	if sub == "init" {
		flags.StringVar(&address, "address", "", "")
		flags.IntVar(&firstPort, "first-port", 8443, "")
	}
	err := flags.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, serverUsage)
	}
	pos := flags.Args()
	if err != nil || blank(pos) {
		return serverMisuse(errOut)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var act func(*managed.Installation) error
	switch {
	case sub == "init" && len(pos) == 0 && address != "":
		act = func(in *managed.Installation) error {
			return serverInit(ctx, in, address, firstPort, out)
		}
	case sub == "user" && len(pos) == 2 && pos[0] == "add":
		act = func(in *managed.Installation) error { return serverAddUser(ctx, in, pos[1], out, errOut) }
	case sub == "status" && len(pos) == 0:
		act = func(in *managed.Installation) error { return serverStatus(ctx, in, out) }
	case sub == "invite" && len(pos) == 2:
		act = func(in *managed.Installation) error { return serverInvite(ctx, in, pos[0], pos[1], out, errOut) }
	default:
		return serverMisuse(errOut)
	}
	return administer(sub != "status", act, errOut)
}

// administer runs act on this machine's installation; root says whether it
// needs to be root.
func administer(root bool, act func(*managed.Installation) error, errOut io.Writer) int {
	in, err := managedInstallation(root)
	if err == nil {
		err = act(in)
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	return 0
}

func serverMisuse(errOut io.Writer) int {
	_, _ = fmt.Fprintln(errOut, serverUsage)
	return 2
}

func serverInit(ctx context.Context, in *managed.Installation, address string, firstPort int, out io.Writer) error {
	if err := in.Init(ctx, address, firstPort); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "initialized address=%s first_port=%d\n", address, firstPort)
	return err
}

func serverAddUser(ctx context.Context, in *managed.Installation, name string, out, errOut io.Writer) error {
	u, created, err := in.AddUser(ctx, name)
	for _, what := range created {
		_, _ = fmt.Fprintln(errOut, "created", what)
	}
	if err != nil {
		if u.Name != "" {
			_, _ = fmt.Fprintf(errOut, "callosum: user %s is incomplete; what was created stays; finish it with: callosum server user add %s\n", name, name)
		}
		return err
	}
	_, _ = fmt.Fprintf(errOut, "callosum: put this person's Soma settings in %s, then run: systemctl restart %s\n", u.Credentials, u.Service)
	_, err = fmt.Fprintf(out, "user=%s account=%s service=%s endpoint=%s\n", u.Name, u.Account, u.Service, u.Endpoint)
	return err
}

func serverStatus(ctx context.Context, in *managed.Installation, out io.Writer) error {
	all, err := in.Status(ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, s := range all {
		_, _ = fmt.Fprintf(&b, "user=%s state=%s service=%s endpoint=%s", s.Name, s.State, s.Service, s.Endpoint)
		if s.Detail != "" {
			_, _ = fmt.Fprintf(&b, " detail=%q", s.Detail)
		}
		b.WriteString("\n")
	}
	_, err = io.WriteString(out, b.String())
	return err
}

func serverInvite(ctx context.Context, in *managed.Installation, name, device string, out, errOut io.Writer) error {
	invitation, err := in.Invite(ctx, name, device)
	if err != nil {
		return err
	}
	if _, err := out.Write(invitation); err != nil {
		return errors.New("cannot write the invitation; run the command again to replace it")
	}
	_, _ = fmt.Fprintf(errOut, "callosum: this invitation is a secret for %s; it works once and expires soon\n", name)
	return nil
}

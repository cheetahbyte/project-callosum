package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/managed"
)

const serverUsage = `Usage: callosum server init --address TAILSCALE_IP [--first-port PORT]
       callosum server user add NAME
       callosum server status
       callosum server invite NAME DEVICE
       callosum server hub install NAME --listen IP:PORT
       callosum server hub invite NAME DEVICE
       callosum server hub status NAME
       callosum server hub computers NAME
       callosum server hub restart NAME
       callosum server hub uninstall NAME
       callosum server hub list`

type serverNameArg struct {
	Name string `arg:""`
}

type serverInviteArgs struct {
	Name   string `arg:""`
	Device string `arg:""`
}

// managedInstallation is replaced only by tests.
var managedInstallation = managed.System

// serverCommand runs `callosum server ...`. Package managed owns
// provisioning; this function only parses and renders.
func serverCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		Init struct {
			Address   string `required:""`
			FirstPort int    `default:"8443"`
		} `cmd:""`
		User struct {
			Add serverNameArg `cmd:""`
		} `cmd:""`
		Status struct{}         `cmd:""`
		Invite serverInviteArgs `cmd:""`
		Hub    serverHubArgs    `cmd:""`
	}
	parsed, code := parseServiceSyntax(&cli, "callosum server", serverUsage, args, out, errOut)
	if parsed == nil {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command := parsed.Selected().Path()
	var act func(*managed.Installation) error
	switch command {
	case "init":
		if cli.Init.Address != "" {
			act = func(in *managed.Installation) error {
				return serverInit(ctx, in, cli.Init.Address, cli.Init.FirstPort, out)
			}
		}
	case "user add":
		if !blank([]string{cli.User.Add.Name}) {
			act = func(in *managed.Installation) error { return serverAddUser(ctx, in, cli.User.Add.Name, out, errOut) }
		}
	case "status":
		act = func(in *managed.Installation) error { return serverStatus(ctx, in, out) }
	case "invite":
		if !blank([]string{cli.Invite.Name, cli.Invite.Device}) {
			act = func(in *managed.Installation) error {
				return serverInvite(ctx, in, cli.Invite.Name, cli.Invite.Device, out, errOut)
			}
		}
	default:
		return serverHubCommand(ctx, strings.TrimPrefix(parsed.Selected().Path(), "hub "), cli.Hub, out, errOut)
	}
	if act == nil {
		return syntaxMisuse(errOut, serverUsage)
	}
	return administer(command != "status", act, errOut)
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

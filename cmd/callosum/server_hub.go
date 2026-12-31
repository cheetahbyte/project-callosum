package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/cheetahbyte/project-callosum/internal/managed"
)

type serverHubArgs struct {
	Install struct {
		serverNameArg
		Listen string `required:"" placeholder:"IP:PORT"`
	} `cmd:""`
	Invite    serverInviteArgs `cmd:""`
	Computers serverNameArg    `cmd:""`
	Status    serverNameArg    `cmd:""`
	List      struct{}         `cmd:""`
	Restart   serverNameArg    `cmd:""`
	Uninstall serverNameArg    `cmd:""`
}

func serverHubCommand(ctx context.Context, parsed *kong.Context, args serverHubArgs, out, errOut io.Writer) int {
	verb := parsed.Selected().Name
	var pos []string
	switch verb {
	case "install":
		pos = []string{args.Install.Name}
	case "invite":
		pos = []string{args.Invite.Name, args.Invite.Device}
	case "computers":
		pos = []string{args.Computers.Name}
	case "status":
		pos = []string{args.Status.Name}
	case "restart":
		pos = []string{args.Restart.Name}
	case "uninstall":
		pos = []string{args.Uninstall.Name}
	}
	if blank(pos) {
		return syntaxMisuse(errOut, contextSyntax(parsed))
	}
	act := hubAction(ctx, verb, pos, args.Install.Listen, out, errOut)
	if act == nil {
		return syntaxMisuse(errOut, contextSyntax(parsed))
	}
	return administer(verb != "status" && verb != "list", act, errOut)
}

// hubAction returns what verb does, or nil if the arguments do not fit it.
func hubAction(ctx context.Context, verb string, pos []string, listen string, out, errOut io.Writer) func(*managed.Installation) error {
	switch {
	case verb == "install" && len(pos) == 1 && listen != "":
		return func(in *managed.Installation) error {
			h, err := in.InstallHub(ctx, pos[0], listen)
			if err == nil {
				_, _ = fmt.Fprintf(errOut, "callosum: invite a Computer with: callosum server hub invite %s DEVICE\n", h.User)
			}
			return printHubs(out, err, h)
		}
	case verb == "invite" && len(pos) == 2:
		return func(in *managed.Installation) error { return hubInvite(ctx, in, pos[0], pos[1], out, errOut) }
	case verb == "computers" && len(pos) == 1:
		return func(in *managed.Installation) error {
			peers, err := in.HubComputers(ctx, pos[0])
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(peers)
		}
	case verb == "status" && len(pos) == 1:
		return func(in *managed.Installation) error {
			h, err := in.HubStatus(ctx, pos[0])
			return printHubs(out, err, h)
		}
	case verb == "list" && len(pos) == 0:
		return func(in *managed.Installation) error {
			all, err := in.Hubs(ctx)
			return printHubs(out, err, all...)
		}
	case verb == "restart" && len(pos) == 1:
		return func(in *managed.Installation) error {
			h, err := in.RestartHub(ctx, pos[0])
			return printHubs(out, err, h)
		}
	case verb == "uninstall" && len(pos) == 1:
		return func(in *managed.Installation) error {
			h, err := in.UninstallHub(ctx, pos[0])
			if err == nil {
				_, err = fmt.Fprintf(out, "uninstalled user=%s service=%s; its pairings are kept\n", h.User, h.Service)
			}
			return err
		}
	}
	return nil
}

// printHubs prints hubs unless getting them failed with err.
func printHubs(out io.Writer, err error, hubs ...managed.Hub) error {
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, h := range hubs {
		_, _ = fmt.Fprintf(&b, "user=%s state=%s service=%s", h.User, h.State, h.Service)
		if h.Endpoint != "" {
			_, _ = fmt.Fprintf(&b, " endpoint=%s", h.Endpoint)
		}
		if h.Detail != "" {
			_, _ = fmt.Fprintf(&b, " detail=%q", h.Detail)
		}
		b.WriteString("\n")
	}
	_, err = io.WriteString(out, b.String())
	return err
}

func hubInvite(ctx context.Context, in *managed.Installation, name, device string, out, errOut io.Writer) error {
	token, err := in.InviteComputer(ctx, name, device)
	if err != nil {
		return err
	}
	if _, err := out.Write(token); err != nil {
		return errors.New("cannot write the invitation; run the command again for a new one")
	}
	_, _ = fmt.Fprintln(errOut, "callosum: this invitation is a secret; it works once, for 10 minutes or until the hub restarts")
	return nil
}

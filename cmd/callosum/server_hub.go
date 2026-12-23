package main

import (
	"context"
	"encoding/json"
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

// serverHubCommand runs `callosum server hub ...`, see serverCommand.
func serverHubCommand(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		return serverMisuse(errOut)
	}
	verb := args[0]
	if verb == "--help" || verb == "-h" {
		return printText(out, serverUsage)
	}
	pos, listen, err := hubArguments(verb, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, serverUsage)
	}
	if err != nil || blank(pos) {
		return serverMisuse(errOut)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	act := hubAction(ctx, verb, pos, listen, out, errOut)
	if act == nil {
		return serverMisuse(errOut)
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

// hubArguments accepts --listen before and after NAME.
func hubArguments(verb string, args []string) (pos []string, listen string, err error) {
	flags := flag.NewFlagSet("callosum server hub", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	if verb == "install" {
		flags.StringVar(&listen, "listen", "", "")
	}
	if err = flags.Parse(args); err == nil && verb == "install" && flags.NArg() > 0 {
		pos = flags.Args()[:1]
		err = flags.Parse(flags.Args()[1:])
	}
	return append(pos, flags.Args()...), listen, err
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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

const deviceUsage = `Usage: callosum device invite [--socket PATH] NAME
       callosum device redeem < invitation`

// maxInvitation bounds the invitation read from stdin.
const maxInvitation = 4 << 10

// deviceCommand runs `callosum device SUBCOMMAND ...`. Invitations belong to
// the serving host and package remote.
func deviceCommand(args []string, out, errOut io.Writer) int {
	var cli struct {
		Invite struct {
			Socket string
			Name   string `arg:""`
		} `cmd:""`
		Redeem struct{} `cmd:""`
	}
	if len(args) > 0 && args[0] == "help" {
		return printText(out, deviceUsage)
	}
	parsed, code := parseServiceSyntax(&cli, "callosum device", deviceUsage, args, out, errOut)
	if parsed == nil {
		return code
	}
	if parsed.Command() == "redeem" {
		return redeemInvitation(os.Stdin, out, errOut)
	}
	if strings.TrimSpace(cli.Invite.Name) == "" {
		return syntaxMisuse(errOut, deviceUsage)
	}
	return inviteDevice(cli.Invite.Socket, cli.Invite.Name, out, errOut)
}

func inviteDevice(socket, name string, out, errOut io.Writer) int {
	path, err := socketPath(hostRuntime(), socket)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	c := client.New(path)
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	invited, err := c.InviteClient(ctx, name)
	if err != nil {
		return hostAdminError(errOut, "invite the device", err)
	}
	if _, err := fmt.Fprintln(out, invited.Invitation); err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: cannot write the invitation; run the command again to replace it")
		return 1
	}
	_, _ = fmt.Fprintf(errOut, "callosum: invitation for %s expires at %s and works once, while this host keeps running\n", name, invited.ExpiresAt.Local().Format(time.TimeOnly))
	return 0
}

func redeemInvitation(in io.Reader, out, errOut io.Writer) int {
	// A cut-off invitation does not parse, so the limit needs no own error.
	text, err := io.ReadAll(io.LimitReader(in, maxInvitation))
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum: cannot read the invitation from stdin")
		return 1
	}
	invitation, err := remote.ParseInvitation(string(text))
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostCallTimeout)
	defer cancel()
	enrollment, err := invitation.Redeem(ctx)
	switch {
	case errors.Is(err, remote.ErrInvitationRefused):
		_, _ = fmt.Fprintf(errOut, "callosum: %v; ask for a new one\n", err)
		return 1
	case errors.Is(err, remote.ErrEnrollmentUncertain):
		_, _ = fmt.Fprintf(errOut, "callosum: %v; on the host, run callosum host list; if the device is listed, revoke it and invite it under another name\n", err)
		return 1
	case err != nil:
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	result := struct {
		remote.Enrollment
		SomaKey string `json:"soma_key,omitempty"`
	}{enrollment, invitation.SomaKey}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		_, _ = fmt.Fprintf(errOut, "callosum: cannot write the credential; on the host, revoke %s and invite this device under another name\n", enrollment.Name)
		return 1
	}
	return 0
}

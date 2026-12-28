package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

const hostManageUsage = `Usage: callosum host assistant --credential-file - manage

Manage the assistants of a paired personal host, for programs. Reads one JSON
object from stdin: {"credential": ENROLLMENT, "request": REQUEST}. The
credential is as for --credential-file and is only used to reach the host.
REQUEST names an action with exactly its fields; IDs are stable IDs:

  detail id · create name · remove id · remember id text · avatar id avatar
  set-memory id memory revision
  profile id · set-profile id instructions skills revision
  projects · add-project id project_id · remove-project id project_id
  assign id objective · end id responsibility_id
  integrations · add-integration definition · test-integration server
  remove-integration server · assign-integration id server
  unassign-integration id server

avatar is the JSON of assistant avatar and definition that of an MCP
definition file. Prints the JSON of the matching local command: detail and
create as read assistant, projects as read projects, profile and set-profile
as assistant profile, and integrations as integration; the others print {}.
Everything happens on the host, in its workspace. Only test-integration
starts a server, and nothing starts assistant work.`

// maxManageInput bounds the credential and the largest request a host takes.
const maxManageInput = maxCredential + 1<<20

// hostManageCommand runs `callosum host assistant ... manage`. Its input
// may hold secrets, so errors never quote it.
func hostManageCommand(args []string, file string, in io.Reader, out, errOut io.Writer) int {
	if slices.Equal(args, []string{"--help"}) || slices.Equal(args, []string{"-h"}) {
		return printText(out, hostManageUsage)
	}
	if len(args) != 0 || file != "-" {
		_, _ = fmt.Fprintln(errOut, hostManageUsage)
		return 2
	}
	var input struct {
		Credential json.RawMessage    `json:"credential"`
		Request    wire.ManageRequest `json:"request"`
	}
	data, err := io.ReadAll(io.LimitReader(in, maxManageInput+1))
	if err == nil && len(data) <= maxManageInput {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err = dec.Decode(&input); err == nil && !errors.Is(dec.Decode(new(any)), io.EOF) {
			err = errors.New("trailing data")
		}
	}
	if err != nil || len(data) > maxManageInput || input.Request.Action == "" {
		_, _ = fmt.Fprintln(errOut, "callosum: expected one JSON object of at most 1 MiB with a credential and a request on stdin; see manage --help")
		return 2
	}
	c, err := pairedClient("-", bytes.NewReader(input.Credential))
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", err)
		return 1
	}
	defer c.CloseIdleConnections()
	timeout := hostCallTimeout
	if input.Request.Action == wire.ManageTestIntegration {
		timeout += time.Minute // a definition's longest startup
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	view, err := c.ManageAssistants(ctx, input.Request)
	switch {
	case err == nil:
		return writeJSON(view, out, errOut)
	case input.Request.Action.Changes() && unconfirmed(err):
		_, _ = fmt.Fprintln(errOut, "callosum: the host did not confirm the change; it may have been made: check it before trying again")
		return 1
	}
	return hostedAssistants{c: c, out: out, errOut: errOut}.failed(err)
}

// unconfirmed reports whether a failed request may have reached the host.
func unconfirmed(err error) bool {
	if refused := (*client.Error)(nil); errors.As(err, &refused) || errors.Is(err, remote.ErrPinMismatch) {
		return false
	}
	dial, ok := errors.AsType[*net.OpError](err)
	return !ok || dial.Op != "dial"
}

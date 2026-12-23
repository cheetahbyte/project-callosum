package computercli

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/transfer"
)

func runtimeSend(c command, args []string) error {
	fs := flags("runtime send")
	state := fs.String("state", "", "")
	id := fs.String("computer", "", "")
	workspace := fs.String("workspace", "", "")
	source := fs.String("source", "", "")
	dest := fs.String("destination", "", "")
	if err := parse(fs, args, 0, "--state, --computer, --workspace, --source and --destination are", state, id, workspace, source, dest); err != nil {
		return err
	}
	client, err := controlFor(*state)
	if err != nil {
		return err
	}
	path, err := filepath.Abs(*source)
	if err != nil {
		return err
	}
	err = transfer.Send(c.ctx, path, *dest, func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		out := client.Do(ctx, computer.Request{Computer: *id, Workspace: *workspace, Capability: computer.CapTransfer, OperationID: computer.NewID("op_"), Args: raw}, nil)
		if out.Status != computer.StatusOK {
			return nil, fmt.Errorf("transfer %s: %s", out.Status, out.Error)
		}
		return out.Result, nil
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.out, "sent to %s workspace %s: %s\n", *id, *workspace, *dest)
	return err
}

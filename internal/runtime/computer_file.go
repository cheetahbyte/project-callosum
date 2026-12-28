package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

// fetchComputerFile reads one file from the workspace of the named Computer.
// It never retries, reads locally or uses another Computer.
func fetchComputerFile(ctx context.Context, dataDir, computerID, workspace, file string) (attachment.Item, error) {
	if !filepath.IsAbs(dataDir) {
		return attachment.Item{}, errors.New("this runtime has no paired computers")
	}
	client := control.NewClient(filepath.Join(dataDir, computersDir, control.SocketName))
	id, n := computer.NewID("file_"), 0
	data, err := computer.FetchFile(ctx, file, func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
		n++
		out := client.Do(ctx, computer.Request{
			Computer: computerID, Workspace: workspace, Capability: computer.CapFile,
			OperationID: id + "-" + strconv.Itoa(n), Args: args,
		}, nil)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case out.Status == computer.StatusOK:
			return out.Result, nil
		case out.Status == computer.StatusDenied:
			return nil, errors.New("the selected computer does not offer files from this workspace; it may need a newer Callosum")
		case out.Status == computer.StatusDisconnected, out.Status == computer.StatusInterrupted:
			return nil, errors.New("the connection to the selected computer is unavailable; the file was not read")
		}
		return nil, errors.New(out.Error)
	})
	if err != nil {
		return attachment.Item{}, err
	}
	return attachment.NewItem(path.Base(filepath.ToSlash(file)), data)
}

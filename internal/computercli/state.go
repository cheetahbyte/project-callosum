package computercli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

func closeIgnoring(c io.Closer) { _ = c.Close() }

func listenControl(ctx context.Context, dir string) (net.Listener, error) {
	sock := filepath.Join(dir, control.SocketName)
	if len(sock) > 103 {
		return nil, errors.New("control socket path is too long; use a shorter --state path")
	}
	info, err := os.Lstat(sock)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case info.Mode().Type() != fs.ModeSocket:
		return nil, errors.New("control socket path exists and is not a socket")
	default:
		if removeErr := os.Remove(sock); removeErr != nil {
			return nil, removeErr
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", sock)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		closeIgnoring(ln)
		return nil, err
	}
	return ln, nil
}

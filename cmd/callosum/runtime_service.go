package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const runtimeServiceUsage = `Usage: callosum runtime ensure|install|status|stop|start|restart|uninstall

Keep this checkout's host running without a terminal, as a service of your
OS user: a LaunchAgent on macOS, a systemd user service on Linux. It runs
callosum host serve on this checkout's private default socket and opens no
network port. Nothing is installed unless you ask, and each checkout and
CALLOSUM_HOME has its own service. install, start and restart are refused
while a host you started yourself serves this checkout, and return once the
service's host answers. stop and restart cancel the host's active runs.
uninstall keeps history, settings and files.

ensure reuses a responding host or starts a private host without installing a login service.
All other actions write {"installed":BOOL,"running":BOOL,"label":TEXT} to
stdout. The service does not see this shell's environment: connect with
callosum soma connect instead of SOMA_* variables.`

// manageService is replaced only by tests.
var manageService = background.Manage

// servicePoll is the pause between two looks for the service's host.
const servicePoll = 50 * time.Millisecond

// runtimeServiceCommand runs `callosum runtime ACTION` for the host of this
// checkout. Package background owns the service; this function names the
// checkout and keeps the service and a foreground host apart.
func runtimeServiceCommand(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("callosum runtime", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may echo a private argument.
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return printText(out, runtimeServiceUsage)
	}
	if err != nil || flags.NArg() != 1 {
		return runtimeServiceMisuse(errOut)
	}
	action, serves := flags.Arg(0), false
	switch action {
	case "ensure":
		c, workspace, lookupErr := chatHost(hostRuntime(), dataDir())
		if lookupErr != nil {
			return shown(lookupErr, errOut)
		}
		defer c.CloseIdleConnections()
		if err = ensureRuntime(context.Background(), c, workspace); err != nil {
			return shown(err, errOut)
		}
		return 0
	case "install", "start", "restart":
		serves = true
	case "status", "stop", "uninstall":
	default:
		return runtimeServiceMisuse(errOut)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	job, err := runtimeJob(hostRuntime())
	var status background.Status
	switch {
	case err != nil:
	case serves:
		status, err = serveInBackground(ctx, action, job)
	default:
		status, err = manageService(ctx, action, job)
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		if ctx.Err() != nil {
			return 130
		}
		return 1
	}
	return writeJSON(status, out, errOut)
}

func runtimeServiceMisuse(errOut io.Writer) int {
	_, _ = fmt.Fprintln(errOut, runtimeServiceUsage)
	return 2
}

// runtimeJob is the service of this checkout: `host serve` on the default
// socket, which the service finds from its directory and data directory.
func runtimeJob(rt *runtime.Runtime) (background.Job, error) {
	dir := dataDir()
	switch {
	case dir == "":
		return background.Job{}, runtime.ErrNoDataDir
	case !filepath.IsAbs(dir):
		return background.Job{}, runtime.ErrDataDirRelative
	}
	data, err := canonicalPath(dir)
	if err != nil {
		return background.Job{}, fmt.Errorf("cannot resolve the data directory: %w", err)
	}
	workspace, err := rt.Workspace()
	if err != nil {
		return background.Job{}, err
	}
	// Not resolved further: a package manager's link survives an upgrade.
	executable, err := os.Executable()
	if err != nil {
		return background.Job{}, fmt.Errorf("cannot find this executable: %w", err)
	}
	return background.Job{
		Role: background.RoleRuntime, Executable: executable, Directory: workspace, DataDir: data,
		Args: []string{"host", "serve"},
	}, nil
}

// canonicalPath resolves the symlinks of the part of path that exists, so
// that a data directory names the same service before and after its creation.
func canonicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	if _, statErr := os.Lstat(path); statErr == nil {
		return "", err // a dangling link, not a missing directory
	}
	parent, err := canonicalPath(filepath.Dir(path))
	return filepath.Join(parent, filepath.Base(path)), err
}

// serveInBackground performs an action after which the service's host
// serves the checkout, and returns once that host answers. It refuses while
// a host that is not the service's answers there: the two would compete for
// the socket, and the service could not take over its runs.
func serveInBackground(ctx context.Context, action string, job background.Job) (background.Status, error) {
	path, err := client.SocketPath(job.DataDir, job.Directory)
	if err != nil {
		return background.Status{}, err
	}
	before, err := manageService(ctx, "status", job)
	if err != nil {
		return before, err
	}
	c := client.New(path)
	defer c.CloseIdleConnections()
	old, err := hostInstance(ctx, c, job.Directory)
	switch {
	case ctx.Err() != nil:
		return before, errors.New("interrupted; nothing was changed")
	case errors.Is(err, client.ErrUnavailable):
	case before.Running:
		// The service's own host, which may be starting or stopping.
	case err != nil:
		return before, fmt.Errorf("cannot tell who serves %s; nothing was changed: %w", path, err)
	default:
		return before, errors.New("a host you started yourself already serves this checkout; stop it first (Ctrl-C where it runs); nothing was changed")
	}
	if action != "restart" {
		old = ""
	}
	status, err := manageService(ctx, action, job)
	if err != nil {
		return status, err
	}
	if err := awaitHost(ctx, c, job.Directory, old); err != nil {
		return status, err
	}
	// Asked again: the service may have been starting when it was changed.
	return manageService(ctx, "status", job)
}

// awaitHost waits until a host other than the instance old serves workspace.
func awaitHost(ctx context.Context, c *client.Client, workspace, old string) error {
	wait, cancel := context.WithTimeout(ctx, hostCallTimeout)
	defer cancel()
	for {
		instance, err := hostInstance(wait, c, workspace)
		if err == nil && instance != old {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("stopped waiting for the service's host; the service was changed, see callosum runtime status")
		case <-wait.Done():
			return errors.New("the service was changed, but its host does not answer; run callosum runtime stop, then callosum host serve here to see why")
		case <-time.After(servicePoll):
		}
	}
}

// hostInstance returns the instance that serves workspace on c's socket.
func hostInstance(ctx context.Context, c *client.Client, workspace string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
	defer cancel()
	info, err := c.Host(ctx)
	if err == nil && info.Workspace != workspace {
		return "", errors.New("the host there serves another workspace")
	}
	return info.InstanceID, err
}

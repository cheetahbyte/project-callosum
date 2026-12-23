//go:build darwin || linux

package computercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

// Tests substitute a manager so the CLI never installs a real service.
var manageBackground = background.Manage

func init() {
	for _, verb := range []string{"install", "status", "start", "stop", "restart", "uninstall"} {
		actions["runtime "+verb] = serviceAction(background.RoleHub, verb)
		actions["computer "+verb] = serviceAction(background.RoleConnector, verb)
	}
}

func serviceAction(role, verb string) action {
	return func(c command, args []string) error {
		job := background.Job{Role: role}
		if verb == "install" {
			var err error
			job, err = computerJob(role, args)
			if err != nil {
				return err
			}
		} else if len(args) != 0 {
			return fmt.Errorf("%w: %s takes no arguments", errUsage, verb)
		}
		status, err := manageBackground(c.ctx, verb, job)
		if err != nil {
			return err
		}
		return json.NewEncoder(c.out).Encode(status)
	}
}

// Capture explicit paths, not a launch shell or its environment. Preflight
// existing foreground locks, then release them before the service starts.
func computerJob(role string, args []string) (background.Job, error) {
	job := background.Job{Role: role}
	exe, err := os.Executable()
	if err != nil {
		return job, err
	}
	job.Executable, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return job, err
	}
	job.Directory, err = os.UserHomeDir()
	if err != nil {
		return job, err
	}
	switch role {
	case background.RoleHub:
		job.Args, err = hubArgs(args)
	case background.RoleConnector:
		job.Args, err = connectorArgs(args)
		if path, findErr := exec.LookPath("cua-driver"); findErr == nil {
			job.DriverDir = filepath.Dir(path)
		}
	default:
		return job, errUsage
	}
	return job, err
}

func hubArgs(args []string) ([]string, error) {
	fs := flags("runtime install")
	state := fs.String("state", "", "")
	listen := fs.String("listen", "", "")
	if err := parse(fs, args, 0, "--state and --listen are", state, listen); err != nil {
		return nil, err
	}
	endpoint, err := netip.ParseAddrPort(*listen)
	addr := endpoint.Addr().Unmap()
	if err != nil || addr.IsUnspecified() || addr.IsMulticast() || endpoint.Port() == 0 {
		return nil, fmt.Errorf("%w: --listen requires a specific interface IP and a nonzero port", errUsage)
	}
	dir, err := serviceState(*state, true)
	if err != nil {
		return nil, err
	}
	if len(filepath.Join(dir, control.SocketName)) > 103 {
		return nil, errors.New("control socket path is too long; use a shorter --state path")
	}
	lock, err := computer.LockState(dir)
	if err != nil {
		return nil, err
	}
	closeIgnoring(lock)
	return []string{"computer", "hub", "serve", "--state", dir, "--listen", endpoint.String()}, nil
}

// Services outlive the invoking shell; never bind a relative state path to
// the service manager's working directory.
func serviceState(path string, create bool) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsFunc(path, unicode.IsControl) {
		return "", fmt.Errorf("%w: --state needs an absolute directory path", errUsage)
	}
	return computer.PrivateState(filepath.Clean(path), create)
}

func connectorArgs(args []string) ([]string, error) {
	states, workspaces, err := connectionFlags("computer install", args)
	if err != nil {
		return nil, err
	}
	out := []string{"computer", "connect"}
	for _, path := range states {
		dir, checkErr := serviceState(path, false)
		if checkErr != nil {
			return nil, checkErr
		}
		lock, lockErr := computer.LockState(dir)
		if lockErr != nil {
			return nil, lockErr
		}
		defer closeIgnoring(lock)
		if err = computer.CheckPairing(dir); err != nil {
			return nil, err
		}
		if err = resolveWorkspaces(dir, workspaces); err != nil {
			return nil, err
		}
		out = append(out, "--state", dir)
	}
	names := make([]string, 0, len(workspaces))
	for name := range workspaces {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		path := workspaces[name]
		info, statErr := os.Stat(path) //nolint:gosec // G703: this is the operator's resolved workspace, not a received path.
		if statErr != nil || !info.IsDir() || strings.ContainsFunc(name, unicode.IsSpace) {
			return nil, errors.New("use a workspace name without spaces and an existing directory")
		}
		out = append(out, "--workspace", name+"="+path)
	}
	return out, nil
}

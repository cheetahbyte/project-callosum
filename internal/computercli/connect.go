package computercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

func connectionFlags(name string, args []string) ([]string, map[string]string, error) {
	fs := flags(name)
	var states []string
	fs.Func("state", "paired state directory (repeat for each runtime)", func(path string) error {
		if strings.TrimSpace(path) == "" {
			return errUsage
		}
		states = append(states, path)
		return nil
	})
	workspaces := workspaceFlags(fs)
	if err := parse(fs, args, 0, ""); err != nil {
		return nil, nil, err
	}
	if len(states) == 0 || len(workspaces) == 0 {
		return nil, nil, fmt.Errorf("%w: --state DIR and --workspace NAME=PATH required", errUsage)
	}
	return states, workspaces, nil
}

func computerConnect(c command, args []string) error {
	states, workspaces, err := connectionFlags("computer connect", args)
	if err != nil {
		return err
	}
	for i, path := range states {
		dir, err := computer.PrivateState(path, false)
		if err != nil {
			return err
		}
		lock, err := computer.LockState(dir)
		if err != nil {
			return err
		}
		defer closeIgnoring(lock)
		states[i] = dir
		if err = resolveWorkspaces(dir, workspaces); err != nil {
			return err
		}
	}
	var device computer.Desktop
	if path, err := exec.LookPath("cua-driver"); err == nil {
		lock, err := lockDesktop()
		if err != nil {
			return err
		}
		defer closeIgnoring(lock)
		driver, err := desktop.NewDriver(path)
		if err != nil {
			return err
		}
		device = desktop.NewController(driver)
	}
	_, _ = fmt.Fprintf(c.diag, "Paired runtimes can transfer files and run native commands as this OS user, including outside workspaces. Desktop via Cua Driver: %t.\n", device != nil)
	return serveConnections(c.ctx, device, states, workspaces, c.diag)
}

// Keep all drivers for this user's graphical session behind one controller.
func lockDesktop() (*os.File, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir, err := computer.PrivateState(filepath.Join(home, ".callosum", "desktop"), true)
	if err != nil {
		return nil, err
	}
	lock, err := computer.LockState(dir)
	if err != nil {
		return nil, fmt.Errorf("use one computer connect process with repeated --state arguments: %w", err)
	}
	return lock, nil
}

// A revoked pairing exits independently without taking down other connections.
func serveConnections(ctx context.Context, device computer.Desktop, states []string, workspaces map[string]string, diag io.Writer) error {
	logger := slog.New(slog.NewTextHandler(diag, nil))
	errs := make(chan error, len(states))
	for _, dir := range states {
		go func() {
			err := computer.RunAgent(ctx, computer.AgentConfig{StateDir: dir, Desktop: device, Native: true, Workspaces: workspaces, Log: logger})
			if err != nil {
				logger.Error("pairing stopped", "pairing", filepath.Base(dir), "error", err)
			}
			errs <- err
		}()
	}
	var result error
	for range states {
		result = errors.Join(result, <-errs)
	}
	return result
}

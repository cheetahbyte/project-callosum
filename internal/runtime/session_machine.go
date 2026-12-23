package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// MachinePreference reads a runtime-wide role. An unset role returns an empty selector.
func (rt *Runtime) MachinePreference(role string) (string, error) {
	path, err := rt.machinePreferencePath(role)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path) //nolint:gosec // Fixed role filenames in the private data directory.
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	value := strings.TrimSuffix(string(raw), "\n")
	if !validMachineTarget(value) {
		return "", errors.New("invalid saved machine preference")
	}
	return value, nil
}

// SetMachinePreference saves local or an exact paired target. Empty clears the role.
func (rt *Runtime) SetMachinePreference(role, target string) error {
	path, err := rt.machinePreferencePath(role)
	if err != nil {
		return err
	}
	if target == "" {
		removeErr := os.Remove(path)
		if errors.Is(removeErr, os.ErrNotExist) {
			return nil
		}
		return removeErr
	}
	if !validMachineTarget(target) {
		return machineInput("expected local or exact COMPUTER/WORKSPACE")
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		return mkdirErr
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".machine-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.WriteString(target + "\n")
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (rt *Runtime) machinePreferencePath(role string) (string, error) {
	if role != "development" && role != "testing" {
		return "", machineInput("expected development or testing")
	}
	if rt.opt.DataDir == "" {
		return "", ErrNoDataDir
	}
	if !filepath.IsAbs(rt.opt.DataDir) {
		return "", ErrDataDirRelative
	}
	return filepath.Join(rt.opt.DataDir, "machine-preferences", role), nil
}

func validMachineTarget(target string) bool {
	id, ws, ok := strings.Cut(target, "/")
	return target == "local" || (ok && id != "" && len(id) <= 128 && ws != "" && len(ws) <= 256 && !strings.Contains(ws, "/") && strings.IndexFunc(target, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0)
}

func machineInput(message string) error {
	return &inference.InputError{Field: "machine", Message: message}
}

func (rt *Runtime) selectSessionMachine(ctx context.Context, selector string) (string, string, error) {
	if selector == "" || selector == "local" {
		return "", "", nil
	}
	if selector == "development" || selector == "testing" {
		target, err := rt.MachinePreference(selector)
		if err != nil {
			return "", "", err
		}
		if target == "" {
			return "", "", machineInput("no " + selector + " machine preference is set")
		}
		if target == "local" {
			return "", "", nil
		}
		selector = target
	}
	if !validMachineTarget(selector) {
		return "", "", machineInput("expected local, development, testing or exact COMPUTER/WORKSPACE")
	}
	id, ws, _ := strings.Cut(selector, "/")
	if err := rt.checkSessionComputer(ctx, id, ws); err != nil {
		return "", "", err
	}
	return id, ws, nil
}

func (rt *Runtime) checkSessionComputer(ctx context.Context, id, ws string) error {
	paired := rt.pairedComputers(false)
	if paired == nil {
		return machineInput("the paired Computer owner is unavailable; no work started")
	}
	list, err := paired.client.Computers(ctx)
	if err != nil {
		return fmt.Errorf("check selected machine: %w", err)
	}
	for _, c := range list {
		if c.ID != id || !c.Connected {
			continue
		}
		for _, capability := range c.Capabilities {
			if capability.Workspace == ws && (capability.Name == computer.CapList || capability.Name == computer.CapRead || capability.Name == computer.CapEdit || capability.Name == computer.CapShell) {
				return nil
			}
		}
	}
	return machineInput("the selected Computer/workspace is unavailable; no work started")
}

// applySessionMachine runs after receipt and liveness checks. Text-only
// follow-ups never acquire the pinned workspace or any of its tools.
func (rt *Runtime) applySessionMachine(ctx context.Context, store *history.Store, workspace string, d *admission) error {
	if !d.workspaceTools() {
		return nil
	}
	if d.Conversation != "" {
		prior, err := store.ConversationMachine(ctx, workspace, d.Conversation)
		if err != nil {
			return beginError(err, *d)
		}
		d.previousMachine, d.checkMachine = prior, true
	}
	selector := d.Machine
	if selector == "" {
		selector = d.previousMachine
	}
	if selector == "" {
		return nil
	}
	if d.Computer != "" {
		return machineInput("change the saved machine instead of overriding its Computer for one turn")
	}
	id, ws, err := rt.selectSessionMachine(ctx, selector)
	if err != nil {
		return err
	}
	d.machine = "local"
	d.sessionLocalOnly = id == ""
	if id != "" {
		if d.placedSession {
			return machineInput("paired Computer sessions cannot provision a local worktree")
		}
		d.machine = id + "/" + ws
		d.Computer, d.ComputerWorkspace, d.sessionRemoteOnly = id, ws, true
	}
	return nil
}

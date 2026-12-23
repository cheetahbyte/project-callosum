package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

func computerPair(c command, args []string) error {
	fs := flags("computer pair")
	state := fs.String("state", "", "")
	if err := parse(fs, args, 0, "--state is", state); err != nil {
		return err
	}
	dir, err := privateState(*state, true)
	if err != nil {
		return err
	}
	// No token in flags, log output or files. Read one line so a terminal
	// operator can paste it and press Enter without also sending EOF.
	reader := bufio.NewReader(&io.LimitedReader{R: c.in, N: 8193})
	token, err := reader.ReadString('\n')
	if (err != nil && !errors.Is(err, io.EOF)) || len(token) > 8192 || strings.TrimSpace(token) == "" {
		return errors.New("give a valid pairing token on stdin (one line)")
	}
	lock, err := lockState(dir)
	if err != nil {
		return err
	}
	defer closeIgnoring(lock)
	id, err := computer.Pair(c.ctx, dir, token)
	if err != nil {
		// The token supplies the address, and even a pinned peer can send
		// arbitrary refusal text. Neither belongs in a diagnostic.
		return errors.New("pairing failed; check connectivity and that the token is fresh and this state directory is not already paired")
	}
	_, err = fmt.Fprintf(c.out, "paired %s\n", id)
	return err
}

func workspaceFlags(fs *flag.FlagSet) map[string]string {
	workspaces := map[string]string{}
	fs.Func("workspace", "Expose a named workspace for all supported operations", func(value string) error {
		name, path, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(name) == "" || path == "" || workspaces[name] != "" {
			return errUsage
		}
		workspaces[name] = path
		return nil
	})
	return workspaces
}

func computerServe(c command, args []string) error {
	fs := flags("computer serve")
	state := fs.String("state", "", "")
	workspaces := workspaceFlags(fs)
	if err := parse(fs, args, 0, "--state is", state); err != nil {
		return err
	}
	if len(workspaces) == 0 {
		return fmt.Errorf("%w: --workspace NAME=PATH required", errUsage)
	}
	dir, err := privateState(*state, false)
	if err != nil {
		return err
	}
	lock, err := lockState(dir)
	if err != nil {
		return err
	}
	defer closeIgnoring(lock)
	if err := resolveWorkspaces(dir, workspaces); err != nil {
		return err
	}
	return computer.RunAgent(c.ctx, computer.AgentConfig{
		StateDir: dir, Workspaces: workspaces,
		Log: slog.New(slog.NewTextHandler(c.diag, nil)),
	})
}

func resolveWorkspaces(state string, workspaces map[string]string) error {
	state, err := filepath.EvalSymlinks(state)
	if err != nil {
		return err
	}
	for name, path := range workspaces {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		root, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return err
		}
		if err := checkDisjoint(root, state); err != nil {
			return err
		}
		workspaces[name] = root
	}
	return nil
}

func checkDisjoint(a, b string) error {
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		ancestor, err := os.Stat(pair[0]) //nolint:gosec // G703: compare two operator-selected roots by identity.
		if err != nil {
			return err
		}
		for path := pair[1]; ; path = filepath.Dir(path) {
			info, err := os.Stat(path) //nolint:gosec // G703: inspect ancestors of the resolved root for overlap.
			if err != nil {
				return err
			}
			// Compare directories by identity, not spelling (e.g. case aliases
			// on macOS after symlinks have been resolved).
			if os.SameFile(ancestor, info) {
				return errors.New("the exposed Workspace and Computer state directory must not overlap")
			}
			if filepath.Dir(path) == path {
				break
			}
		}
	}
	return nil
}

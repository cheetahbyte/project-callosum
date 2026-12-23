package localtools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const sandboxPath = "/usr/bin/sandbox-exec"

func protectedShell(workspace string, p ShellProtection) (string, []string, error) {
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", nil, fmt.Errorf("resolve shell workspace: %w", err)
	}
	var profile strings.Builder
	profile.WriteString("(version 1)\n(allow default)\n")
	var args []string
	dirs := []string{p.DataDir}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		dirs = append(dirs, filepath.Join(home, ".callosum"))
	}
	seen := make(map[string]bool)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		path, err := canonicalShellPath(dir)
		if err != nil {
			return "", nil, fmt.Errorf("resolve protected runtime directory: %w", err)
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		key := fmt.Sprintf("data%d", len(seen))
		// Git worktrees are deliberately stored here, not in private state.
		// Do not resolve the exception through a symlink.
		args = append(args, "-D", key+"="+path, "-D", key+"Work="+filepath.Join(path, "workspaces"))
		fmt.Fprintf(&profile, `(deny file-write* (require-all (subpath (param %q)) (require-not (subpath (param %q)))))`+"\n", key, key+"Work")
		// getcwd needs directory reads along the current path, including
		// when an assistant starts in its private bookkeeping directory.
		fmt.Fprintf(&profile, `(deny file-read-data (require-all (subpath (param %q)) (require-not (require-any (subpath (param %q))`, key, key+"Work")
		if rel, err := filepath.Rel(path, workspace); err == nil && filepath.IsLocal(rel) {
			for dir, i := workspace, 0; ; dir, i = filepath.Dir(dir), i+1 {
				ancestor := fmt.Sprintf("%sCwd%d", key, i)
				args = append(args, "-D", ancestor+"="+dir)
				fmt.Fprintf(&profile, ` (require-all (vnode-type DIRECTORY) (literal (param %q)))`, ancestor)
				if dir == path {
					break
				}
			}
		}
		profile.WriteString("))))\n")
		fmt.Fprintf(&profile, `(deny network-outbound (remote unix-socket (subpath (param %q))))`+"\n", key)
	}
	if p.ControlSocket != "" {
		path, err := canonicalShellPath(p.ControlSocket)
		if err != nil {
			return "", nil, fmt.Errorf("resolve protected runtime socket: %w", err)
		}
		args = append(args, "-D", "socket="+path, "-D", "lock="+path+".lock")
		profile.WriteString(`(deny file-read-data file-write* (literal (param "socket")) (literal (param "lock")))` + "\n")
		profile.WriteString(`(deny network-outbound (remote unix-socket (path-literal (param "socket"))))` + "\n")
	}
	if len(args) == 0 {
		return shellPath, nil, nil
	}
	return sandboxPath, append(args, "-p", profile.String(), shellPath), nil
}

// canonicalShellPath resolves the existing prefix without creating paths for
// ephemeral runs or requiring the control socket to have been bound yet.
func canonicalShellPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("protected path must be absolute")
	}
	path = filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		// A dangling symlink is not a missing path: don't guess its target.
		return "", err
	}
	parent, name := filepath.Dir(path), filepath.Base(path)
	if parent == path {
		return "", err
	}
	resolved, err = canonicalShellPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, name), nil
}

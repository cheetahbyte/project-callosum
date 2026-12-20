// Package workspace decides where a session works: it validates a
// requested directory and detects when the path a session works in no
// longer names the directory it chose. Clients keep their own state and
// commands and ask this package before they change or use the workspace.
// It also provisions a separate Git checkout for parallel work (Provision).
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrInvalid means a requested workspace is not a usable directory.
var ErrInvalid = errors.New("not a usable workspace")

// ErrStale means the workspace path no longer names the directory the
// scope chose: it was replaced, retargeted or removed.
var ErrStale = errors.New("no longer the directory the session chose")

// Resolve returns the absolute, cleaned workspace that path names, taken
// literally: "~", "$VAR", globs and quotes are not expanded or
// interpreted. A relative path is resolved against base, which must be
// absolute. The result must be a directory the process can open. Errors
// wrap ErrInvalid.
func Resolve(base, path string) (string, error) {
	dir, _, err := resolve(base, path)
	return dir, err
}

// resolve is Resolve that also returns the identity of the directory it
// opened.
func resolve(base, path string) (string, os.FileInfo, error) {
	switch {
	case strings.TrimSpace(path) == "":
		return "", nil, fmt.Errorf("an empty path: %w", ErrInvalid)
	case strings.ContainsRune(path, 0):
		return "", nil, fmt.Errorf("a path with a NUL byte: %w", ErrInvalid)
	case !filepath.IsAbs(path) && !filepath.IsAbs(base):
		return "", nil, fmt.Errorf("%q is relative and there is no absolute workspace to resolve it against: %w", path, ErrInvalid)
	}
	dir := path
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %s%s: %w", dir, reason(err), literal(path), ErrInvalid)
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("%s is not a directory: %w", dir, ErrInvalid)
	}
	f, err := os.Open(dir)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %s: %w", dir, reason(err), ErrInvalid)
	}
	defer func() { _ = f.Close() }()
	// The identity of what was opened, not of what the path named a
	// moment earlier.
	opened, err := f.Stat()
	if err != nil {
		return "", nil, fmt.Errorf("%s: %s: %w", dir, reason(err), ErrInvalid)
	}
	if !opened.IsDir() {
		return "", nil, fmt.Errorf("%s is not a directory: %w", dir, ErrInvalid)
	}
	return dir, opened, nil
}

func reason(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "no such directory"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// literal explains a failed path that a shell would have expanded.
func literal(path string) string {
	if strings.HasPrefix(path, "~") || strings.ContainsAny(path, "$*?[") {
		return " (the path is taken literally: ~, $ and wildcards are not expanded)"
	}
	return ""
}

// Scope is where a session works: a directory chosen at start or by a
// switch, the directory itself and not only its path. If the path comes
// to name another directory (a retargeted symlink, a replaced or removed
// directory), Check reports it, so a client can refuse to run there
// rather than act on a directory nobody chose. Check right before each
// run; a change between that check and the run's own use of the path is
// not detected. The zero value is not usable; use Start.
type Scope struct {
	dir      string
	identity os.FileInfo // of the directory dir named when it was chosen
}

// Start chooses the workspace dir, which must be absolute and a usable
// directory.
func Start(dir string) (Scope, error) {
	if !filepath.IsAbs(dir) {
		return Scope{}, fmt.Errorf("%q is not absolute: %w", dir, ErrInvalid)
	}
	resolved, identity, err := resolve(dir, dir)
	if err != nil {
		return Scope{}, err
	}
	return Scope{dir: resolved, identity: identity}, nil
}

// Dir is the current workspace.
func (s Scope) Dir() string { return s.dir }

// Check returns an error wrapping ErrStale if Dir no longer names the
// directory chosen for it, or cannot be checked. It reads the file
// system each time it is called; see Scope.
func (s Scope) Check() error {
	if s.dir == "" {
		return errors.New("the scope was not started")
	}
	now, err := os.Stat(s.dir)
	if err != nil || !os.SameFile(now, s.identity) {
		return fmt.Errorf("%s is %w (it was replaced, retargeted or removed)", s.dir, ErrStale)
	}
	return nil
}

// Change is the outcome of a switch.
type Change struct {
	Scope Scope
	// Moved means the workspace changed: another path, or the same path
	// now naming another directory. Nothing bound to the previous
	// workspace carries over: a client must start a new conversation
	// rather than continue one there.
	Moved bool
}

// Switch moves the scope to path, resolved literally against the current
// workspace, and chooses the directory path names now. On error the scope
// is unchanged; the error wraps ErrInvalid.
func (s Scope) Switch(path string) (Change, error) {
	if s.dir == "" {
		return Change{Scope: s}, errors.New("the scope was not started")
	}
	dir, identity, err := resolve(s.dir, path)
	if err != nil {
		return Change{Scope: s}, err
	}
	if dir == s.dir && os.SameFile(identity, s.identity) {
		return Change{Scope: s}, nil
	}
	return Change{Scope: Scope{dir: dir, identity: identity}, Moved: true}, nil
}

// Package workspace decides where a session works and with which tool
// grant: it validates a requested directory and scopes a grant to the
// workspace it was given for. Clients keep their own state and commands
// and ask this package before they change either.
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Grant is the tool authority a session gives its runs, named like the
// command's tool flags.
type Grant string

// Grants, from least to most authority.
const (
	None     Grant = ""
	ReadOnly Grant = "read-only"
	Write    Grant = "allow-write"
	Native   Grant = "allow-native"
)

// changes reports whether g lets a run change files or execute commands.
func (g Grant) changes() bool { return g == Write || g == Native }

// ErrInvalid means a requested workspace is not a usable directory.
var ErrInvalid = errors.New("not a usable workspace")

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

// Scope is where a session works and the grant its runs get there. The
// grant given at start belongs to the starting workspace, the directory
// itself and not only its path: elsewhere, a grant that changes files or
// executes commands is lowered to read-only, and returning restores it.
// If the starting path comes to name another directory (a retargeted
// symlink, a replaced or removed directory), the grant stays lowered
// there too. The check is made each time Grant is asked, so ask it right
// before each run; a change between that check and the run's own use of
// the path is not detected. The zero value is not usable; use Start.
type Scope struct {
	origin   string
	identity os.FileInfo // of the directory origin named at start
	granted  Grant
	dir      string
}

// Start scopes granted to the workspace dir, which must be absolute and a
// usable directory.
func Start(dir string, granted Grant) (Scope, error) {
	switch granted {
	case None, ReadOnly, Write, Native:
	default:
		return Scope{}, fmt.Errorf("unknown grant %q", granted)
	}
	if !filepath.IsAbs(dir) {
		return Scope{}, fmt.Errorf("%q is not absolute: %w", dir, ErrInvalid)
	}
	resolved, identity, err := resolve(dir, dir)
	if err != nil {
		return Scope{}, err
	}
	return Scope{origin: resolved, identity: identity, granted: granted, dir: resolved}, nil
}

// Dir is the current workspace.
func (s Scope) Dir() string { return s.dir }

// Origin is the workspace the session started in.
func (s Scope) Origin() string { return s.origin }

// Granted is the grant given at start.
func (s Scope) Granted() Grant { return s.granted }

// Grant is the grant runs get in the current workspace. It checks the
// file system each time it is asked; see Scope.
func (s Scope) Grant() Grant {
	if s.granted.changes() && (s.dir != s.origin || s.Displaced()) {
		return ReadOnly
	}
	return s.granted
}

// Displaced reports whether the scope is at the origin's path but that
// path no longer names the directory the session started in, or cannot
// be checked.
func (s Scope) Displaced() bool {
	if s.dir != s.origin {
		return false
	}
	now, err := os.Stat(s.origin)
	return err != nil || !os.SameFile(now, s.identity)
}

// Lowered reports whether the current workspace gets less than was granted.
func (s Scope) Lowered() bool { return s.Grant() != s.granted }

// Change is the outcome of a switch.
type Change struct {
	Scope Scope
	// Moved means the workspace changed. Nothing bound to the previous
	// workspace carries over: a client must start a new conversation
	// rather than continue one there.
	Moved bool
	// Grant changed with the workspace: lowered leaving the origin, or
	// restored returning to it.
	Lowered, Restored bool
}

// Switch moves the scope to path, resolved literally against the current
// workspace. On error the scope is unchanged; the error wraps ErrInvalid.
func (s Scope) Switch(path string) (Change, error) {
	if s.dir == "" {
		return Change{Scope: s}, errors.New("the scope was not started")
	}
	dir, err := Resolve(s.dir, path)
	if err != nil {
		return Change{Scope: s}, err
	}
	next := s
	next.dir = dir
	before, after := s.Grant(), next.Grant()
	return Change{
		Scope:    next,
		Moved:    dir != s.dir,
		Lowered:  after != before && after != s.granted,
		Restored: after != before && after == s.granted,
	}, nil
}

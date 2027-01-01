package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var ErrInvalid = errors.New("not a usable workspace")

var ErrStale = errors.New("no longer the directory the session chose")

func Resolve(base, path string) (string, error) {
	dir, _, err := resolve(base, path)
	return dir, err
}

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

func literal(path string) string {
	if strings.HasPrefix(path, "~") || strings.ContainsAny(path, "$*?[") {
		return " (the path is taken literally: ~, $ and wildcards are not expanded)"
	}
	return ""
}

type Scope struct {
	dir      string
	identity os.FileInfo
}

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

func (s Scope) Dir() string { return s.dir }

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

type Change struct {
	Scope Scope
	Moved bool
}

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

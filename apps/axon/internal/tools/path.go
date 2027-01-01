// Package tools provides the tool registry and shared path helpers.
package tools

import (
	"os"
	"path/filepath"
	"strings"
)

// Written resolves the path actually written, falling back to its resolved directory.
func Written(abs string) string {
	if path, err := filepath.EvalSymlinks(abs); err == nil {
		return path
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(dir, filepath.Base(abs))
	}
	return abs
}

// ResolvePath turns a path argument into a clean absolute path, as Pi's
// resolveToCwd does: a leading "@" is dropped, "~" and "~/" expand to the home
// directory, and a relative path is taken from cwd.
func ResolvePath(cwd, p string) string {
	p = strings.TrimPrefix(p, "@")
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}

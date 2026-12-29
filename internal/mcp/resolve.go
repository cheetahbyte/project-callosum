package mcp

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
)

var userHome = func() string {
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

var errProgramNotFound = errors.New("its program was not found")

// resolve returns the program to launch and the server's environment. An
// absolute command is used as written.
func (d Definition) resolve(ctx context.Context) (string, []string, error) {
	program := d.Command[0]
	if filepath.IsAbs(program) {
		return program, d.Env, nil
	}
	env := slices.Clone(d.Env)
	at := slices.IndexFunc(env, func(v string) bool { return strings.HasPrefix(v, "PATH=") })
	if at < 0 {
		at, env = len(env), append(env, "PATH="+serverPATH)
	}
	if !d.setsPATH {
		if found := loginPATH(ctx); found != "" {
			env[at] = "PATH=" + found
		}
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", nil, errors.New("it did not start in time")
	case ctx.Err() != nil:
		return "", nil, errors.New("the run stopped before it was started")
	}
	if rest, ok := strings.CutPrefix(program, homePrefix); ok {
		home := userHome()
		if !filepath.IsAbs(home) {
			return "", nil, errProgramNotFound
		}
		program = filepath.Join(home, rest)
		if _, err := os.Stat(program); err != nil {
			return "", nil, errProgramNotFound
		}
		return program, env, nil
	}
	for _, dir := range absoluteEntries(strings.TrimPrefix(env[at], "PATH=")) {
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate, env, nil
		}
	}
	return "", nil, errProgramNotFound
}

func absoluteEntries(path string) []string {
	return slices.DeleteFunc(filepath.SplitList(path), func(dir string) bool { return !filepath.IsAbs(dir) })
}

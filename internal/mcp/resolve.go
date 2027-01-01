package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/loginshell"
)

var (
	userHome     = loginshell.UserHome
	userShell    = loginshell.UserShell
	shellTimeout = loginshell.Timeout
)

func loginPATH(ctx context.Context) string {
	return (&loginshell.Source{Shell: userShell, Home: userHome, Timeout: shellTimeout}).PATH(ctx)
}

var errProgramNotFound = errors.New("its program was not found")

func (d Definition) resolve(ctx context.Context) (string, []string, error) {
	program := d.Command[0]
	if filepath.IsAbs(program) && !d.userPATH {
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
	if filepath.IsAbs(program) {
		return program, env, nil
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
	for _, dir := range loginshell.AbsoluteEntries(strings.TrimPrefix(env[at], "PATH=")) {
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate, env, nil
		}
	}
	return "", nil, errProgramNotFound
}

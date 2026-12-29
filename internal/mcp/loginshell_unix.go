//go:build unix

package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const maxShellOutput = 256 << 10

var (
	shellTimeout = 5 * time.Second
	userShell    = func(ctx context.Context) string {
		if shell := databaseShell(ctx); filepath.IsAbs(shell) {
			return shell
		}
		return os.Getenv("SHELL")
	}
	// shellVariables is what a login shell needs to find its own setup.
	shellVariables = []string{"LANG", "LC_ALL", "LC_CTYPE", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "XDG_STATE_HOME", "ZDOTDIR"}
)

func databaseShell(ctx context.Context) string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "darwin" {
		limited, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		out, listErr := exec.CommandContext(limited, "/usr/bin/dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output() //nolint:gosec // G204: a fixed program and the invoking user's own record
		if listErr != nil {
			return ""
		}
		_, shell, _ := strings.Cut(string(out), "UserShell:")
		return strings.TrimSpace(shell)
	}
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		if fields := strings.Split(lines.Text(), ":"); len(fields) == 7 && fields[2] == u.Uid {
			return fields[6]
		}
	}
	return ""
}

// loginPATH returns the absolute entries of the PATH that the user's login,
// interactive shell sets up, or "" when it cannot be read. Nothing else of
// that shell's environment leaves this function.
func loginPATH(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, shellTimeout)
	defer cancel()
	shell := userShell(ctx)
	if !filepath.IsAbs(shell) {
		return ""
	}
	home := userHome()
	env := []string{"HOME=" + home, "SHELL=" + shell, "TERM=dumb", "PATH=" + serverPATH}
	if u, err := user.Current(); err == nil {
		env = append(env, "USER="+u.Username, "LOGNAME="+u.Username)
	}
	for _, name := range shellVariables {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	out, in, err := os.Pipe()
	if err != nil {
		return ""
	}
	defer func() { _ = out.Close() }()
	mark := []byte("callosum-path-" + rand.Text())
	cmd := exec.Command(shell, "-l", "-i", "-c", "echo "+string(mark)+"; /usr/bin/env -0; echo "+string(mark)) //nolint:gosec,noctx // G204: the user's own shell; its group is killed below
	cmd.Env, cmd.Stdout = env, in
	if info, statErr := os.Stat(home); statErr == nil && info.IsDir() {
		cmd.Dir = home
	}
	// A new session has no terminal for the interactive shell to take over,
	// and its process group holds whatever the shell starts.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = in.Close()
	if err != nil {
		return ""
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = out.SetReadDeadline(deadline)
	}
	defer context.AfterFunc(ctx, func() { _ = out.SetReadDeadline(time.Now()) })()
	var seen []byte
	chunk := make([]byte, 4<<10)
	for len(seen) <= maxShellOutput {
		n, err := out.Read(chunk)
		seen = append(seen, chunk[:n]...)
		if _, after, ok := bytes.Cut(seen, append(mark, '\n')); ok {
			if block, _, ok := bytes.Cut(after, mark); ok {
				return pathOf(block)
			}
		}
		if err != nil {
			break
		}
	}
	return ""
}

func pathOf(environment []byte) string {
	for entry := range bytes.SplitSeq(environment, []byte{0}) {
		if path, ok := strings.CutPrefix(string(entry), "PATH="); ok {
			return strings.Join(absoluteEntries(path), string(os.PathListSeparator))
		}
	}
	return ""
}

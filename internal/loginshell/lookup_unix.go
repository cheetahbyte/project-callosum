//go:build unix

package loginshell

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

var shellVariables = []string{"LANG", "LC_ALL", "LC_CTYPE", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "XDG_STATE_HOME", "ZDOTDIR"}

func UserShell(ctx context.Context) string {
	if shell := databaseShell(ctx); filepath.IsAbs(shell) {
		return shell
	}
	return os.Getenv("SHELL")
}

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

func (s *Source) lookup(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	shell := s.Shell(ctx)
	if !filepath.IsAbs(shell) {
		return nil
	}
	home := s.Home()
	env := []string{"HOME=" + home, "SHELL=" + shell, "TERM=dumb", "PATH=" + FixedPATH}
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
		return nil
	}
	defer func() { _ = out.Close() }()
	mark := []byte("callosum-env-" + rand.Text())
	cmd := exec.Command(shell, "-l", "-i", "-c", "echo "+string(mark)+"; /usr/bin/env -0; echo "+string(mark)) //nolint:gosec,noctx // G204: the user's own shell; its group is killed below
	cmd.Env, cmd.Stdout = env, in
	if info, statErr := os.Stat(home); statErr == nil && info.IsDir() {
		cmd.Dir = home
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = in.Close()
	if err != nil {
		return nil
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
				return entries(block)
			}
		}
		if err != nil {
			break
		}
	}
	return nil
}

func entries(block []byte) []string {
	var env []string
	for entry := range strings.SplitSeq(string(block), "\x00") {
		if name, _, ok := strings.Cut(entry, "="); ok && name != "" {
			env = append(env, entry)
		}
	}
	return env
}

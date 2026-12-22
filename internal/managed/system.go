//go:build darwin || linux

package managed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode"
)

// maxDiagnostic bounds the stderr of a failed command kept in its error.
const maxDiagnostic = 2000

// System returns the installation of this machine. It needs Linux with
// systemd, and root when administer is set; it changes nothing by itself.
func System(administer bool) (*Installation, error) {
	if info, err := os.Stat("/run/systemd/system"); runtime.GOOS != "linux" || err != nil || !info.IsDir() {
		return nil, errors.New("managed hosting needs Linux with systemd; nothing was changed")
	}
	if administer && os.Geteuid() != 0 {
		return nil, errors.New("this command needs root: run it with sudo; nothing was changed")
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot locate the callosum executable: %w", err)
	}
	return &Installation{
		ConfigDir: "/etc/callosum", StateDir: "/var/lib/callosum", UnitDir: "/etc/systemd/system",
		Executable: exe, Run: runCommand, Lookup: lookupAccount,
	}, nil
}

func lookupAccount(name string) (Account, bool, error) {
	found, err := user.Lookup(name)
	if _, unknown := errors.AsType[user.UnknownUserError](err); unknown {
		return Account{}, false, nil
	}
	if err != nil {
		return Account{}, false, fmt.Errorf("look up account %s: %w", name, err)
	}
	uid, uidErr := strconv.Atoi(found.Uid)
	gid, gidErr := strconv.Atoi(found.Gid)
	if uidErr != nil || gidErr != nil || uid <= 0 || gid <= 0 {
		return Account{}, false, fmt.Errorf("account %s is privileged or has no usable numeric identity", name)
	}
	return Account{UID: uid, GID: gid}, true, nil
}

// runCommand runs an administrative command to its end: an interrupt takes
// effect between commands, so it cannot stop one halfway through an account
// change. The command gets its own session, which keeps the terminal and
// its interrupts away from it, and none of the administrator's environment.
func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(context.WithoutCancel(ctx), name, args...) //nolint:gosec // Callers pass fixed commands with validated names.
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, printable(diag.Bytes()))
	}
	return out.Bytes(), nil
}

// printable makes a command's diagnostics safe to show on a terminal.
func printable(diag []byte) string {
	text := strings.ToValidUTF8(string(diag[:min(len(diag), maxDiagnostic)]), "?")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text))
}

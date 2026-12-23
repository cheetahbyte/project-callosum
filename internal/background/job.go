//go:build darwin || linux

package background

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// label names the service of a checked job. Every checkout and data
// directory has its own runtime; the other roles exist once per user.
func label(job Job) string {
	name := "dev.callosum." + job.Role
	if job.Role == RoleRuntime {
		sum := sha256.Sum256([]byte(job.Directory + "\x00" + job.DataDir))
		name += "." + hex.EncodeToString(sum[:8])
	}
	return name
}

// check returns job with canonical directories. Its identity is always
// checked, the rest only when it is about to be installed.
func (m *manager) check(job Job, install bool) (Job, error) {
	switch job.Role {
	case RoleHub, RoleConnector, RoleRuntime:
	default:
		return job, errors.New("the role is none of hub, connector and runtime")
	}
	var err error
	if job.Role == RoleRuntime {
		if job.Directory, err = directory("the checkout", job.Directory); err != nil {
			return job, err
		}
		if job.DataDir, err = directory("the data directory", job.DataDir); err != nil {
			return job, err
		}
	}
	if !install {
		return job, nil
	}
	if job.Role != RoleRuntime {
		if job.Directory, err = directory("the working directory", job.Directory); err != nil {
			return job, err
		}
		if job.Directory != m.home {
			return job, errors.New("this service works in the home directory")
		}
		if job.DataDir != "" {
			return job, errors.New("only a runtime has a data directory")
		}
	}
	if err = m.owned(job.Directory); err != nil {
		return job, err
	}
	if job.DataDir != "" {
		if err = m.owned(job.DataDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return job, err
		}
	}
	if err = m.executable(job.Executable); err != nil {
		return job, err
	}
	if err = m.driver(job); err != nil {
		return job, err
	}
	return job, checkArgs(job)
}

func (m *manager) driver(job Job) error {
	switch {
	case job.DriverDir == "":
		return nil
	case job.Role != RoleConnector:
		return errors.New("only a connector uses a desktop driver")
	case strings.Contains(job.DriverDir, ":"):
		return errors.New("the directory of cua-driver cannot be in a PATH because of its ':'")
	}
	return m.executable(filepath.Join(job.DriverDir, "cua-driver"))
}

// checkArgs admits only the foreground commands that a role stands for, so
// that no other command, network listener or stray value is made permanent.
// Its errors do not repeat arguments, which could be misplaced secrets.
func checkArgs(job Job) error {
	refused := fmt.Errorf("the arguments are not those of a %s", job.Role)
	for _, arg := range job.Args {
		if plain(arg) != nil {
			return refused
		}
	}
	if job.Role == RoleRuntime {
		if !slices.Equal(job.Args, []string{"host", "serve"}) {
			return refused
		}
		return nil
	}
	command, second := []string{"runtime", "serve"}, "--listen"
	if job.Role == RoleConnector {
		command, second = []string{"computer", "connect"}, "--workspace"
	}
	// Existing hub registrations still use the old executable and argv.
	if job.Role == RoleHub && len(job.Args) >= 3 && slices.Equal(job.Args[:3], []string{"computer", "hub", "serve"}) {
		command = job.Args[:3]
	}
	if len(job.Args) < len(command) || !slices.Equal(job.Args[:len(command)], command) || (len(job.Args)-len(command))%2 != 0 {
		return refused
	}
	count := map[string]int{}
	for pair := range slices.Chunk(job.Args[len(command):], 2) {
		flag, value := pair[0], pair[1]
		count[flag]++
		ok := false
		switch {
		case flag == "--state":
			ok = filepath.IsAbs(value)
		case flag != second:
		case flag == "--listen":
			addr, err := netip.ParseAddrPort(value)
			ok = err == nil && addr.Port() != 0 && !addr.Addr().IsUnspecified()
		default:
			name, path, _ := strings.Cut(value, "=")
			ok = name != "" && filepath.IsAbs(path)
		}
		if !ok {
			return refused
		}
	}
	if count["--state"] == 0 || count[second] == 0 || job.Role == RoleHub && len(job.Args) != len(command)+4 {
		return refused
	}
	return nil
}

// directory returns the canonical form of an absolute path, which need not
// exist: a deleted checkout still has a service to uninstall.
func directory(what, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s needs an absolute path", what)
	}
	path, err := canonical(path)
	if err != nil {
		return "", err
	}
	if err := plain(path); err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	// systemd reads a working directory to the end of the line, unquoted.
	if strings.HasSuffix(path, `\`) || strings.TrimSpace(path) != path {
		return "", fmt.Errorf("%s ends in a space or backslash, which a service cannot use", what)
	}
	return path, nil
}

// canonical resolves the links in the part of path that exists.
func canonical(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if parent := filepath.Dir(path); errors.Is(err, fs.ErrNotExist) && parent != path {
		if parent, err = canonical(parent); err != nil {
			return "", err
		}
		return filepath.Join(parent, filepath.Base(path)), nil
	}
	return resolved, err
}

func samePath(a, b string) bool {
	a, errA := canonical(a)
	b, errB := canonical(b)
	return errA == nil && errB == nil && a == b
}

// plain refuses text that a definition cannot hold on one line.
func plain(text string) error {
	if !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || r == '\uFFFE' || r == '\uFFFF'
	}) {
		return errors.New("control characters and invalid UTF-8 are not possible in a service")
	}
	return nil
}

// owned requires a directory of this user.
func (m *manager) owned(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if uid, ok := owner(info); !ok || uid != m.uid || !info.IsDir() {
		return fmt.Errorf("%s is not a directory that belongs to you", path)
	}
	return nil
}

// executable requires a program that no other ordinary user can replace.
func (m *manager) executable(path string) error {
	switch {
	case !filepath.IsAbs(path):
		return errors.New("the executable needs an absolute path")
	case strings.Contains(path, "/AppTranslocation/"):
		return errors.New("macOS runs this app from a temporary copy; move the app to Applications and open it there first")
	}
	if err := plain(path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("%s is not an executable file", path)
	}
	if uid, ok := owner(info); !ok || uid != m.uid && uid != 0 || info.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("other users can change %s", path)
	}
	return nil
}

func owner(info fs.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}

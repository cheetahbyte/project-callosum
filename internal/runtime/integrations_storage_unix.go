//go:build darwin || linux

package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// integrationDataDir verifies the trust boundary before history can create
// anything. Check both the configured path's ancestors and the resolved
// location: a link in the workspace must not choose the registry either.
func integrationDataDir(path string, workspace os.FileInfo) (string, error) {
	path = filepath.Clean(path)
	for dir := path; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err == nil && os.SameFile(info, workspace) {
			return "", errIntegrationStorage
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", errIntegrationStorage
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	// Resolve the closest existing ancestor without creating a directory in
	// a workspace or below a dangling symlink.
	base := path
	for {
		if _, err := os.Lstat(base); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) || base == filepath.Dir(base) {
			return "", errIntegrationStorage
		}
		base = filepath.Dir(base)
	}
	resolved, err := filepath.EvalSymlinks(base)
	if err != nil || !trustedIntegrationAncestors(resolved, workspace) {
		return "", errIntegrationStorage
	}
	tail, err := filepath.Rel(base, path)
	if err != nil {
		return "", errIntegrationStorage
	}
	data := filepath.Join(resolved, tail)
	if !trustedIntegrationFiles(data) {
		return "", errIntegrationStorage
	}
	return data, nil
}

func trustedIntegrationAncestors(base string, workspace os.FileInfo) bool {
	for dir := base; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || os.SameFile(info, workspace) || !ownedIntegrationDir(info) {
			return false
		}
		// A sticky ancestor such as /tmp cannot move somebody else's
		// existing child, which is independently checked. The base itself
		// must not permit others to add files or preempt creation though.
		if info.Mode().Perm()&0o022 != 0 && (dir == base || info.Mode()&os.ModeSticky == 0) {
			return false
		}
		if dir == filepath.Dir(dir) {
			return true
		}
	}
}

func trustedIntegrationFiles(data string) bool {
	// These files precede or participate in SQLite opening its database.
	// Refuse indirect, externally writable or non-regular storage.
	for _, name := range []string{"open.lock", "history.db", "history.db-shm", "history.db-wal", "history.db-journal"} {
		info, err := os.Lstat(filepath.Join(data, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
			return false
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(st.Uid) != os.Geteuid() || st.Nlink != 1 {
			return false
		}
	}
	return true
}

func ownedIntegrationDir(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (st.Uid == 0 || int(st.Uid) == os.Geteuid())
}

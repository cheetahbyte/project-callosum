//go:build darwin || linux

package managed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// ensureDir creates dir with mode, or accepts an existing real directory
// that only this user or root can change. It never changes an existing one.
func ensureDir(dir string, mode fs.FileMode) error {
	err := os.Mkdir(dir, 0o700)
	if err == nil {
		return os.Chmod(dir, mode) // independent of the umask
	}
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || !administrative(info) || info.Mode().Perm()&^mode != 0 {
		return fmt.Errorf("%s exists but is not a directory owned by the administrator with mode %#o or stricter; nothing in it was changed", dir, mode)
	}
	return nil
}

// administrative reports whether only the administrator can change info's file.
func administrative(info fs.FileInfo) bool {
	uid, ok := owner(info)
	return ok && (uid == 0 || uid == os.Geteuid()) && info.Mode().Perm()&0o022 == 0
}

func owner(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// trustedExecutable refuses a binary that someone other than the
// administrator could replace: root runs it, and so does every service.
func trustedExecutable(path string) error {
	refused := fmt.Errorf("%s could be replaced by another user; install callosum as a root-owned file such as /usr/local/bin/callosum", path)
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("cannot inspect the callosum executable: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 || !administrative(info) {
		return refused
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("cannot inspect the callosum executable: %w", err)
		}
		// In a sticky directory such as /tmp others cannot replace our entry.
		uid, ok := owner(info)
		sticky := ok && uid == 0 && info.Mode()&fs.ModeSticky != 0
		if !administrative(info) && !sticky {
			return refused
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// createFile writes a complete new file, or fails with fs.ErrExist and
// leaves the existing one alone.
func createFile(path string, data []byte, mode fs.FileMode) error {
	return writeFile(path, data, mode, os.Link)
}

// replaceFile atomically replaces the file at path.
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	return writeFile(path, data, mode, os.Rename)
}

func writeFile(path string, data []byte, mode fs.FileMode, publish func(from, to string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".callosum-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // absent after a rename
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return publish(f.Name(), path)
}

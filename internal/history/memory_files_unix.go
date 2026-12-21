//go:build darwin || linux

package history

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

var errUnsafeMemoryFile = errors.New("unsafe memory file")

type memoryDirectory struct{ fd int }

func (d memoryDirectory) close() { _ = unix.Close(d.fd) }

// Open one component at a time without following links. Every operation
// beneath it is relative to the resulting descriptor.
func (d memoryDirectory) child(name string, create bool) (memoryDirectory, error) {
	flags := unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_RDONLY
	fd, err := unix.Openat(d.fd, name, flags, 0)
	if errors.Is(err, unix.ENOENT) && create {
		err = unix.Mkdirat(d.fd, name, 0o700)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return memoryDirectory{}, err
		}
		if syncErr := unix.Fsync(d.fd); syncErr != nil {
			return memoryDirectory{}, syncErr
		}
		fd, err = unix.Openat(d.fd, name, flags, 0)
	}
	return memoryDirectory{fd}, err
}

func (d memoryDirectory) descend(dirs []string, create bool) (memoryDirectory, error) {
	for _, name := range dirs {
		next, err := d.child(name, create)
		d.close()
		if err != nil {
			return memoryDirectory{}, err
		}
		d = next
	}
	return d, nil
}

func openMemoryDirectory(path string, create bool) (memoryDirectory, error) {
	// Darwin exposes its system scratch paths through these system aliases.
	// Do not resolve any user-selected ancestor or note via a symbolic link.
	if runtime.GOOS == "darwin" && (strings.HasPrefix(path, "/var/") || strings.HasPrefix(path, "/tmp/")) {
		path = "/private" + path
	}
	fd, err := unix.Open("/", unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		return memoryDirectory{}, err
	}
	return (memoryDirectory{fd}).descend(strings.Split(strings.TrimPrefix(path, "/"), "/"), create)
}

func (d memoryDirectory) identity() (string, error) {
	var st unix.Stat_t
	if err := unix.Fstat(d.fd, &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}

func (d memoryDirectory) statRegular(name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return st, err
	}
	return st, regularMemoryFile(st)
}

func regularMemoryFile(st unix.Stat_t) error {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return errUnsafeMemoryFile
	}
	return nil
}

func (d memoryDirectory) read(name string) (string, error) {
	before, err := d.statRegular(name)
	if err != nil {
		return "", err
	}
	fd, err := unix.Openat(d.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Dev != before.Dev || st.Ino != before.Ino {
		return "", errUnsafeMemoryFile
	}
	if err = regularMemoryFile(st); err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxMemoryText+1))
	if err != nil {
		return "", err
	}
	text := string(b)
	if !validMemoryMarkdown(text) {
		return "", errUnsafeMemoryFile
	}
	return text, nil
}

// Publish a complete, synced note without replacing even a racing editor's
// file. An interruption before publication leaves only an untracked temp.
func (d memoryDirectory) publish(name, text string) error {
	tmp := ".callosum-memory-" + randomID()
	fd, err := unix.Openat(d.fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Unlinkat(d.fd, tmp, 0) }()
	f := os.NewFile(uintptr(fd), tmp)
	_, writeErr := f.WriteString(text)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := renameMemoryExclusive(d.fd, tmp, name); err != nil {
		return err
	}
	return unix.Fsync(d.fd)
}

func (d memoryDirectory) checkRegular(name string) error {
	_, err := d.statRegular(name)
	return err
}

func (d memoryDirectory) remove(name string) error {
	if err := d.checkRegular(name); err != nil {
		return err
	}
	// Unlink never follows the final component; the parent is already open.
	if err := unix.Unlinkat(d.fd, name, 0); err != nil {
		return err
	}
	return unix.Fsync(d.fd)
}

func (d memoryDirectory) note(m Memory, create bool) (memoryDirectory, string, error) {
	dirs := []string{m.AssistantID}
	if m.ResponsibilityID != "" {
		dirs = append(dirs, "responsibilities", m.ResponsibilityID)
	}
	parent, err := d.descend(dirs, create)
	return parent, m.ID + ".md", err
}

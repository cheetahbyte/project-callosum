package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/axon/internal/session"
)

// Storage belongs to the host, which must not replace files or symlinks
// while a session is open. Check existing components even for new logs.
func storagePath(root, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || !filepath.IsLocal(rel) || strings.Contains(string(filepath.Separator)+path+string(filepath.Separator), string(filepath.Separator)+".."+string(filepath.Separator)) {
		return errors.New("session path outside storage_dir")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	_, err = r.Stat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Latest reads candidate headers; Find lists session directories. Check their
// inputs before lookup, not just the path returned by ResolveResume.
func checkLookup(root, cwd, resume string) error {
	if strings.ContainsRune(resume, filepath.Separator) || strings.HasSuffix(resume, ".jsonl") {
		return nil
	}
	base := filepath.Join(root, "sessions")
	dir := filepath.Dir(session.Create(root, cwd, "").Path())
	if err := storagePath(root, dir); err != nil {
		return err
	}
	scan := base
	if resume == "last" {
		scan = dir
	}
	entries, err := os.ReadDir(scan)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			if err := storagePath(root, filepath.Join(scan, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

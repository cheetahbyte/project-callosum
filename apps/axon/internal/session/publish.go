package session

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// linkFile is os.Link, replaced in tests to simulate a file system without
// hard links.
var linkFile = os.Link

// publish gives the complete file tmp the name path without ever replacing
// an existing file there, so path never shows partial data. It links where
// the file system supports hard links and otherwise renames without
// replacement. A path that already exists returns an error matching
// fs.ErrExist.
func publish(tmp, path string) error {
	err := linkFile(tmp, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if rerr := renameNoReplace(tmp, path); rerr != nil {
		if errors.Is(rerr, fs.ErrExist) {
			return rerr
		}
		return errors.Join(err, rerr)
	}
	return nil
}

// barrierTop is the highest directory a durable append syncs: root when it
// exists, else the nearest existing ancestor, which receives the entry of the
// first directory created under it.
func barrierTop(root string) string {
	dir := filepath.Clean(root)
	for {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		dir = parent
	}
}

// openTop is the storage root of a log at path, the directory that holds
// sessions/<cwd>/; a log outside that layout is bounded by its own directory.
func openTop(path, cwd string) string {
	dir := filepath.Dir(path)
	if sessions := filepath.Dir(dir); filepath.Base(dir) == encodeCwd(cwd) && filepath.Base(sessions) == "sessions" {
		return filepath.Dir(sessions)
	}
	return dir
}

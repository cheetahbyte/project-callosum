package computer

import (
	"os"
	"path/filepath"
)

// Contains reports whether path, whose links are resolved, is root or below
// it. It compares directories by identity, not spelling, such as case aliases
// on macOS.
func Contains(root, path string) (bool, error) {
	ancestor, err := os.Stat(root)
	if err != nil {
		return false, err
	}
	for ; ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if os.SameFile(ancestor, info) {
			return true, nil
		}
		if filepath.Dir(path) == path {
			return false, nil
		}
	}
}

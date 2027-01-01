package computer

import (
	"os"
	"path/filepath"
)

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

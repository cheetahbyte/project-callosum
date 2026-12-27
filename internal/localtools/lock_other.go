//go:build !(darwin || linux)

package localtools

import (
	"errors"
	"os"
)

const writerSupported = false

// lockDir fails closed where the writer slot cannot be enforced.
func lockDir(*os.File) error {
	return errors.New("workspace writes are not supported on this platform")
}

func releaseDir(dir *os.File) error { return dir.Close() }

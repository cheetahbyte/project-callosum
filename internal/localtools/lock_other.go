//go:build !(darwin || linux)

package localtools

import (
	"errors"
	"os"
)

const writerSupported = false

func lockDir(*os.File, bool) error {
	return errors.New("workspace writes are not supported on this platform")
}

func releaseDir(dir *os.File) error { return dir.Close() }

//go:build !darwin && !linux

package mcp

import (
	"errors"
	"os"
)

func tryLock(*os.File) (bool, error) {
	return false, errors.New("file locks are supported on macOS and Linux only")
}

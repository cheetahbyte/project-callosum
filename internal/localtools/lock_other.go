//go:build !(darwin || linux)

package localtools

import (
	"errors"
	"os"
)

// lockDir fails closed where the writer slot cannot be enforced.
func lockDir(*os.File) error {
	return errors.New("workspace writes are not supported on this platform")
}

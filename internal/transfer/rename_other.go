//go:build !darwin && !linux

package transfer

import "errors"

// renameNew fails closed where an exclusive rename is not available.
func renameNew(int, string, int, string) error { return errors.ErrUnsupported }

//go:build !linux && !darwin

package session

import "errors"

func renameNoReplace(from, to string) error { return errors.ErrUnsupported }

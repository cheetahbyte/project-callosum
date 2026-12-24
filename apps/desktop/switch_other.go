//go:build !darwin

package main

import "errors"

func newNativeSwitch(string, bool, func(bool)) (platformSwitch, error) {
	return nil, errors.ErrUnsupported
}

//go:build !darwin

package main

import (
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func newMascot(runtime.AvatarItem, int) (mascotRenderer, error) { return nil, errors.ErrUnsupported }

func silhouette(runtime.AvatarItem) (outline, eyes string, err error) {
	return "", "", errors.ErrUnsupported
}

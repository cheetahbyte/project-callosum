//go:build !darwin && !linux

package client

import (
	"context"
	"errors"
)

type LaunchOptions struct {
	Options
	Executable string
	Env        []string
}

func OpenOrStart(context.Context, LaunchOptions) (*Client, bool, error) {
	return nil, false, errors.New("callosum hosts run on macOS and Linux only")
}

//go:build !darwin && !linux

package client

import (
	"context"
	"errors"
)

// LaunchOptions is a host to open, and how to start it when none answers.
type LaunchOptions struct {
	Options
	Executable string
	Env        []string
}

// OpenOrStart is not supported here: hosts run on macOS and Linux only.
func OpenOrStart(context.Context, LaunchOptions) (*Client, bool, error) {
	return nil, false, errors.New("callosum hosts run on macOS and Linux only")
}

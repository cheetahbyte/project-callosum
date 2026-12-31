//go:build !unix

package mcp

import (
	"errors"
	"os"
	"os/exec"
)

var errUnsupported = errors.New("MCP stdio servers are supported on macOS and Linux only")

func supported() error { return errUnsupported }

func checkOwner(os.FileInfo) error { return refuse("%s", errUnsupported.Error()) }

type group struct{}

func startGroup() (*group, error) { return nil, errUnsupported }

func (*group) join(*exec.Cmd) {}

func (*group) kill() {}

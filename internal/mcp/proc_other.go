//go:build !unix

package mcp

import (
	"errors"
	"os"
	"os/exec"
)

// Stdio servers are not launched here: without process groups a server's
// descendants could not be stopped with it. These keep the package building.

var errUnsupported = errors.New("MCP stdio servers are supported on macOS and Linux only")

func supported() error { return errUnsupported }

func checkOwner(os.FileInfo) error { return refuse("%s", errUnsupported.Error()) }

type group struct{}

func startGroup() (*group, error) { return nil, errUnsupported }

func (*group) join(*exec.Cmd) {}

func (*group) kill() {}

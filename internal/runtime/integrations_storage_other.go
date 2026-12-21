//go:build !(darwin || linux)

package runtime

import (
	"errors"
	"os"
)

func integrationDataDir(string, os.FileInfo) (string, error) {
	return "", errors.New("MCP integrations require macOS or Linux")
}

//go:build darwin || linux

package runtime

import (
	"fmt"
	"os"
	"syscall"
)

func directoryIdentity(info os.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%x.%x", stat.Dev, stat.Ino)
}

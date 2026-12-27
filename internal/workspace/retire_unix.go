//go:build unix

package workspace

import (
	"os"
	"syscall"
)

func directoryID(info os.FileInfo) (device, inode uint64, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return 0, 0, false
	}
	return opaque(stat.Dev), stat.Ino, true
}

// opaque keeps the bits of a device number, whose type differs by platform.
func opaque[T int32 | uint32 | int64 | uint64](device T) uint64 { return uint64(device) }

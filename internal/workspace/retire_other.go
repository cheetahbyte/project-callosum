//go:build !unix

package workspace

import "os"

func directoryID(os.FileInfo) (device, inode uint64, ok bool) { return 0, 0, false }

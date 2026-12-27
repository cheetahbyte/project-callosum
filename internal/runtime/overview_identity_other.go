//go:build !(darwin || linux)

package runtime

import "os"

func directoryIdentity(os.FileInfo) string { return "" }

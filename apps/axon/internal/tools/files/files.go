// Package files implements file discovery, search, image viewing, and legacy file tools.
package files

import (
	"github.com/cheetahbyte/axon/internal/tools"
)

func init() {
	tools.Register(imageTool{})
	tools.Register(readTool{})
	tools.Register(writeTool{})
	tools.Register(grepTool{})
	tools.Register(findTool{})
	tools.Register(lsTool{})
}

func limitOr(v *float64, def int) int {
	if v == nil {
		return def
	}
	return max(1, int(*v))
}

package callosum

import (
	"runtime/debug"
	"sync"
)

func Version() string { return "0.3.1" }

var Revision = sync.OnceValue(func() string {
	info, ok := debug.ReadBuildInfo()
	if ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
})

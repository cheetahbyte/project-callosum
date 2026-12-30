// Package callosum shares release metadata between the runtime and clients.
package callosum

import (
	"runtime/debug"
	"sync"
)

// Version identifies the runtime release independently of client builds.
func Version() string { return "0.2.6" }

// Revision is empty in builds without VCS metadata.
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

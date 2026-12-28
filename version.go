// Package callosum shares release metadata between the runtime and clients.
package callosum

import (
	_ "embed"
	"encoding/json"
	"runtime/debug"
	"sync"
)

//go:embed apps/desktop/mygo.json
var manifest []byte

// Version uses the same release number as the desktop package.
var Version = sync.OnceValue(func() string {
	var app struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(manifest, &app); err != nil {
		panic(err)
	}
	return app.Version
})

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

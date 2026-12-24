// Package native bridges the Android Compose interface to the Go phone runtime.
package native

import "github.com/egoist/mygo/native"

// Screen is the root Android native view that renders phone state and emits UI actions.
//
//mygo:native
//mygo:mainthread
type Screen interface {
	native.View
	SetState(stateJSON string)
	OnAction(fn func(actionJSON string))
	CacheDir() string
	InstallAPK(path string) error
}

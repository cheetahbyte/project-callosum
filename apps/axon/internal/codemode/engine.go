package codemode

// Engine runs codemode scripts with the Starlark interpreter, each in a
// fresh thread with fresh globals. It keeps nothing between scripts.
type Engine struct{}

// New returns a Starlark script engine.
func New() *Engine { return &Engine{} }

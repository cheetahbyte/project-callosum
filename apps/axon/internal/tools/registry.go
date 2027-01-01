package tools

import (
	"sort"

	"github.com/cheetahbyte/axon/internal/core"
)

var registry = map[string]core.Tool{}

// Register adds a tool by name and panics if that name is already registered.
func Register(t core.Tool) {
	name := t.Spec().Name
	if _, dup := registry[name]; dup {
		panic("tools: duplicate tool " + name)
	}
	registry[name] = t
}

// ExplicitOnly keeps legacy file tools available to guests and named
// allowlists, but not to the local agent or wildcard subagents.
func ExplicitOnly(t core.Tool) bool {
	switch t.Spec().Name {
	case "read", "write", "ls":
		return true
	}
	return false
}

// All returns the registered tools sorted by name.
func All() []core.Tool {
	all := make([]core.Tool, 0, len(registry))
	for _, t := range registry {
		all = append(all, t)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Spec().Name < all[j].Spec().Name })
	return all
}

// Get looks up a registered tool by name.
func Get(name string) (core.Tool, bool) {
	t, ok := registry[name]
	return t, ok
}

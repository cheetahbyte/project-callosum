package inference

// ToolNames returns the workspace tools a offers, in the order they are
// offered, and whether a is a known access mode. It is the one mapping from
// an access mode to tools: delegation policy and clients derive from it.
func (a Access) ToolNames() ([]string, bool) {
	tools, err := toolsFor(a, "")
	if err != nil {
		return nil, false
	}
	names := make([]string, len(tools.specs))
	for i, t := range tools.specs {
		names[i] = t.Name
	}
	return names, true
}

// Allows reports whether a offers every tool other offers. Unknown modes
// allow nothing and are allowed by nothing.
func (a Access) Allows(other Access) bool {
	mine, ok := a.ToolNames()
	theirs, known := other.ToolNames()
	if !ok || !known {
		return false
	}
	held := make(map[string]bool, len(mine))
	for _, name := range mine {
		held[name] = true
	}
	for _, name := range theirs {
		if !held[name] {
			return false
		}
	}
	return true
}

// Delegable reports whether a delegated child may be offered a: a child
// gets no tools or read-only tools, whatever its parent holds.
func (a Access) Delegable() bool {
	return a == AccessNone || a == AccessReadOnly
}

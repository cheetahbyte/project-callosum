package codemode

import "strings"

var builtinCallable = map[string]bool{
	"image": true, "read": true, "grep": true, "find": true, "ls": true, "multi_grep": true,
	"bash": true, "edit": true, "write": true, "fetch_content": true, "web_search": true,
}

const mcpPrefix = "mcp__"

// Callable reports whether a script may call the tool named name (S5).
func Callable(name string) bool {
	return builtinCallable[name] || strings.HasPrefix(name, mcpPrefix)
}

// Ident maps a tool name to the property name scripts use (S6).
func Ident(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 0x80 && (r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

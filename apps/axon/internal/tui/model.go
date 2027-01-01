package tui

import "strings"

// ModelLabel formats known model IDs for display only. Preserve provider
// prefixes and unfamiliar IDs so distinct models remain distinguishable.
func ModelLabel(ref string) string {
	i := strings.LastIndexByte(ref, '/') + 1
	prefix, id := ref[:i], ref[i:]
	if rest, ok := strings.CutPrefix(id, "gpt-"); ok {
		version, family, _ := strings.Cut(rest, "-")
		switch family {
		case "astra", "sol", "luna", "terra":
			return prefix + strings.ToUpper(family[:1]) + family[1:] + " " + version
		}
		return prefix + "GPT-" + rest
	}
	if rest, ok := strings.CutPrefix(id, "claude-"); ok {
		family, version, ok := strings.Cut(rest, "-")
		if ok && family != "" && version != "" && strings.Trim(version, "0123456789-") == "" {
			return prefix + strings.ToUpper(family[:1]) + family[1:] + " " + strings.Replace(version, "-", ".", 1)
		}
	}
	return ref
}

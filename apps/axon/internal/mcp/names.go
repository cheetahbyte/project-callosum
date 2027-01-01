package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

const maxToolName = 64

func sanitizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func nameHash(tool string, digits int) string {
	sum := sha256.Sum256([]byte(tool))
	return hex.EncodeToString(sum[:])[:digits]
}

// MappedNames returns the name each tool of a server has everywhere:
// mcp__<server>__<tool> with other characters replaced by _. A tool whose
// name collides with another, or is longer than 64 bytes, gets a suffix of
// _ and six hex digits of the SHA-256 of its original name. The result is
// parallel to tools and does not depend on their order.
func MappedNames(server string, tools []string) []string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	prefix := "mcp__" + sanitizeName(server) + "__"
	plain := make([]string, len(tools))
	count := map[string]int{}
	for i, t := range tools {
		plain[i] = prefix + sanitizeName(t)
		count[plain[i]]++
	}
	out := make([]string, len(tools))
	for i, t := range tools {
		if count[plain[i]] > 1 || len(plain[i]) > maxToolName {
			out[i] = suffixed(plain[i], t, 6)
		} else {
			out[i] = plain[i]
		}
	}
	// A suffixed name can in turn meet another name; widen the hash of the
	// tools in the group, ordered by original name so the result is stable.
	for digits := 7; digits <= 32; digits++ {
		seen := map[string][]int{}
		for i, n := range out {
			seen[n] = append(seen[n], i)
		}
		clash := false
		for _, idx := range seen {
			if len(idx) < 2 {
				continue
			}
			clash = true
			sort.Slice(idx, func(a, b int) bool { return tools[idx[a]] < tools[idx[b]] })
			for _, i := range idx {
				out[i] = suffixed(plain[i], tools[i], digits)
			}
		}
		if !clash {
			return out
		}
	}
	for i := range out {
		if n := tools[i]; n != "" {
			out[i] = suffixed(plain[i], fmt.Sprintf("%s#%d", n, i), 12)
		}
	}
	return out
}

func suffixed(plain, original string, digits int) string {
	suffix := "_" + nameHash(original, digits)
	if len(plain)+len(suffix) > maxToolName {
		plain = plain[:maxToolName-len(suffix)]
	}
	return plain + suffix
}

package hooks

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var (
	nameList    = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9_\- ,|]+$`) })
	listSep     = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[|,]`) })
	ifRule      = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`(?s)^([^(]+)(?:\((.*)\))?$`) })
	commandSep  = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`&&|\|\||[;|\n]`) })
	envPrefix   = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(\w+=\S*\s+)+`) })
	substitutes = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("\\$\\(|`") })
)

// Match reports whether a group's matcher selects value: empty or "*" match
// everything, a plain list of names matches exactly, and anything else is an
// unanchored regular expression. An invalid expression matches nothing.
func Match(matcher, value string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	if nameList().MatchString(matcher) {
		for _, name := range listSep().Split(matcher, -1) {
			if strings.TrimSpace(name) == value {
				return true
			}
		}
		return false
	}
	re, err := regexp.Compile(matcher)
	if err != nil {
		return false
	}
	return re.MatchString(value)
}

// MatchIf evaluates a handler's "if" rule, Tool(pattern), against a tool
// call. As in Claude Code, a rule that cannot be evaluated lets the hook run.
func MatchIf(rule, toolName string, input map[string]any, cwd string) bool {
	m := ifRule().FindStringSubmatchIndex(rule)
	if m == nil || rule[m[2]:m[3]] != toolName {
		return false
	}
	if m[4] < 0 {
		return true
	}
	pattern := rule[m[4]:m[5]]
	if command, ok := input["command"].(string); ok {
		if substitutes().MatchString(command) {
			return true
		}
		test := glob(pattern, ".*")
		for _, part := range commandSep().Split(command, -1) {
			if test.MatchString(envPrefix().ReplaceAllString(strings.TrimSpace(part), "")) {
				return true
			}
		}
		return false
	}
	if path, ok := input["file_path"].(string); ok {
		subject := filepath.Base(path)
		if strings.Contains(pattern, "/") {
			if rel, err := filepath.Rel(cwd, path); err == nil {
				subject = rel
			}
		}
		return glob(pattern, "[^/]*").MatchString(subject)
	}
	return true
}

// glob turns a pattern with * and ** into an anchored expression; star is
// what a single * stands for.
func glob(pattern, star string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); {
		switch {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString(".*")
			i += 3
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i += 2
		case pattern[i] == '*':
			b.WriteString(star)
			i++
		default:
			j := i
			for j < len(pattern) && pattern[j] != '*' {
				j++
			}
			b.WriteString(regexp.QuoteMeta(pattern[i:j]))
			i = j
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

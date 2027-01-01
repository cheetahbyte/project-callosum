package prompt

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Template is a named prompt with a body that can accept arguments.
type Template struct {
	Name        string
	Description string
	Body        string
}

// LoadTemplates loads prompt templates from the configured sources.
func LoadTemplates(s Sources) []Template {
	var dirs []string
	if s.Root != "" {
		dirs = append(dirs, filepath.Join(s.Root, "prompts"))
	}
	dirs = append(dirs, s.ExtraPromptDirs...)
	seen := map[string]bool{}
	var out []Template
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			if seen[name] {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, e.Name())) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
			if err != nil {
				continue
			}
			fm, body := parseFrontmatter(string(data))
			seen[name] = true
			out = append(out, Template{Name: name, Description: fm["description"], Body: strings.TrimSpace(body)})
		}
	}
	if !seen["super"] {
		out = append(out, Template{Name: "super", Description: "Coordinate leads and workers on a task", Body: superTemplate})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

const superTemplate = `Coordinate the following task using separate agents: $ARGUMENTS

Delegate bounded, independent parts to coordinating leads with Agent and can_delegate: true. Give each lead an outcome, constraints, and explicit ownership; leads can delegate implementation and investigation to workers. Use concise, stable 3-5 word task descriptions for the Agent UI labels so work remains identifiable across progress updates. Let Axon's default agent routing choose agents and models; do not specify a model unless the task requires an override. Parallelize independent work, review the results, and verify the combined outcome.`

var placeholder = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`\$(ARGUMENTS|@|[1-9])`) })

func splitArgs(s string) []string {
	var args []string
	var cur strings.Builder
	inQuote, started := false, false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			started = true
		case !inQuote && (r == ' ' || r == '\t' || r == '\n' || r == '\r'):
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, cur.String())
	}
	return args
}

// ExpandTemplate substitutes argument placeholders or appends the arguments if none are present.
func ExpandTemplate(t Template, args string) string {
	args = strings.TrimSpace(args)
	list := splitArgs(args)
	if !placeholder().MatchString(t.Body) {
		if args == "" {
			return t.Body
		}
		return t.Body + "\n" + args
	}
	all := strings.Join(list, " ")
	return placeholder().ReplaceAllStringFunc(t.Body, func(m string) string {
		if m == "$@" || m == "$ARGUMENTS" {
			return all
		}
		if i := int(m[1] - '1'); i < len(list) {
			return list[i]
		}
		return ""
	})
}

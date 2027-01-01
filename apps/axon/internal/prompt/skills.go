package prompt

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Sources identifies the directories and settings used to assemble prompts.
type Sources struct {
	Root            string
	Cwd             string
	ExtraSkillDirs  []string
	ExtraPromptDirs []string
	ToolGuidance    string // usage text of a tool provider, added to the tools section
}

// Skill describes a discovered skill and its prompt metadata.
type Skill struct {
	Name              string
	Description       string
	PromptDescription string
	Path              string
	Hidden            bool
}

func skillDirs(s Sources) []string {
	var dirs []string
	if s.Root != "" {
		dirs = append(dirs, filepath.Join(s.Root, "skills"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".agents", "skills"))
	}
	for _, d := range ancestors(s.Cwd) {
		dirs = append(dirs, filepath.Join(d, ".agents", "skills"))
	}
	return append(dirs, s.ExtraSkillDirs...)
}

// ancestors returns dir and its parents, nearest first.
func ancestors(dir string) []string {
	if dir == "" {
		return nil
	}
	dir = filepath.Clean(dir)
	var out []string
	for {
		out = append(out, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			return out
		}
		dir = parent
	}
}

// LoadSkills indexes skills from the configured sources in precedence order.
func LoadSkills(s Sources) []Skill {
	return LoadSkillDirs(skillDirs(s)...)
}

// LoadSkillDirs indexes only the supplied directories, in precedence order.
func LoadSkillDirs(dirs ...string) []Skill {
	seen := map[string]bool{}
	var skills []Skill
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			path, err := filepath.Abs(filepath.Join(dir, e.Name(), "SKILL.md"))
			if err != nil {
				continue
			}
			data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
			if err != nil {
				continue
			}
			fm, _ := parseFrontmatter(string(data))
			name, desc := fm["name"], fm["description"]
			if name == "" || desc == "" || seen[name] {
				continue
			}
			seen[name] = true
			skills = append(skills, Skill{
				Name:              name,
				Description:       desc,
				PromptDescription: strings.TrimSpace(fm["prompt-description"]),
				Path:              path,
				Hidden:            strings.EqualFold(fm["disable-model-invocation"], "true"),
			})
		}
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills
}

var codeSpan = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("(?s)```.*?(?:```|\\z)|~~~.*?(?:~~~|\\z)|`[^`\\n]*`") })

const skillPrefix = "/skill:"

// InCode reports whether the byte offset pos of text lies in a code span or
// fenced block, where inline skills are not expanded.
func InCode(text string, pos int) bool {
	for _, loc := range codeSpan().FindAllStringIndex(text, -1) {
		if pos >= loc[0] && pos < loc[1] {
			return true
		}
	}
	return false
}

func isSkillNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-'
}

func isSkillTerminator(c byte) bool {
	return strings.IndexByte(" \t\r\n.,!?;:)]", c) >= 0
}

// ExpandInlineSkills expands inline skill references in text and returns
// the expanded text along with the names of skills it referenced.
func ExpandInlineSkills(text string, skills []Skill) (string, []string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	byName := make(map[string]Skill, len(skills))
	for _, sk := range skills {
		byName[sk.Name] = sk
	}
	masked := []byte(text)
	for _, loc := range codeSpan().FindAllStringIndex(text, -1) {
		for i := loc[0]; i < loc[1]; i++ {
			masked[i] = ' '
		}
	}
	var out strings.Builder
	var unknown []string
	seenUnknown := map[string]bool{}
	last := 0
	for i := 0; i < len(masked); {
		j := bytes.Index(masked[i:], []byte(skillPrefix))
		if j < 0 {
			break
		}
		start := i + j
		i = start + len(skillPrefix)
		if start > 0 && !strings.ContainsRune(" \t\r\n", rune(masked[start-1])) {
			continue
		}
		end := i
		for end < len(masked) && isSkillNameByte(masked[end]) {
			end++
		}
		if end == i || (end < len(masked) && !isSkillTerminator(masked[end])) {
			continue
		}
		name := text[i:end]
		sk, ok := byName[name]
		var body string
		if ok {
			var err error
			if body, err = SkillBody(sk); err != nil {
				ok = false
			}
		}
		if !ok {
			if !seenUnknown[name] {
				seenUnknown[name] = true
				unknown = append(unknown, name)
			}
			i = end
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString("<skill name=\"" + escapeAttr(sk.Name) + "\" path=\"" + escapeAttr(sk.Path) + "\">\n")
		out.WriteString(body)
		out.WriteString("\n</skill>")
		last = end
		i = end
	}
	out.WriteString(text[last:])
	return out.String(), unknown
}

// SkillBody returns the skill's SKILL.md without its frontmatter, trimmed.
func SkillBody(sk Skill) (string, error) {
	data, err := os.ReadFile(sk.Path)
	if err != nil {
		return "", err
	}
	_, body := parseFrontmatter(string(data))
	return strings.TrimSpace(body), nil
}

func escapeAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", "\"", "&quot;", "<", "&lt;", ">", "&gt;").Replace(s)
}

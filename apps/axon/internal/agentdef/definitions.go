// Package agentdef reads subagent definitions, in the owner's Pi format. It
// runs nothing.
package agentdef

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheetahbyte/axon/internal/prompt"
)

// MentionPrefix starts a mention of a subagent in a prompt: @agent-<name>.
const MentionPrefix = "@agent-"

// SkillsMode determines how a subagent receives skills.
type SkillsMode string

// These modes select whether to inherit, omit, or preload skills.
const (
	SkillsInherit SkillsMode = "inherit" // the child's own skills index
	SkillsNone    SkillsMode = "none"
	SkillsList    SkillsMode = "list" // Skills are preloaded into the prompt
)

// Definition describes a subagent's role and configuration.
type Definition struct {
	Name        string
	DisplayName string // "" shows Name
	Description string
	Model       string   // "provider/model"; "" inherits
	Thinking    string   // "" inherits
	MaxTurns    int      // 0: unlimited
	Tools       []string // axon tool names or "*"; nil: the default set; empty: none
	SkillsMode  SkillsMode
	Skills      []string
	Append      bool // prompt_mode: append
	Enabled     bool
	Body        string
	Path        string // "" for a built-in
}

// LoadDefinitions reads *.md in each dir, in order, after Builtin(); a later
// definition replaces an earlier one of the same name, compared
// case-insensitively. Disabled definitions are kept with Enabled false.
func LoadDefinitions(dirs []string) (defs []Definition, warnings []string) {
	defs = Builtin()
	index := map[string]int{}
	for i, d := range defs {
		index[strings.ToLower(d.Name)] = i
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("agents: cannot read %s: %v", dir, err))
			}
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			d, ok := loadDefinition(path, &warnings)
			if !ok {
				continue
			}
			key := strings.ToLower(d.Name)
			if i, found := index[key]; found {
				defs[i] = d
			} else {
				index[key] = len(defs)
				defs = append(defs, d)
			}
		}
	}
	return defs, warnings
}

func loadDefinition(path string, warnings *[]string) (Definition, bool) {
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		*warnings = append(*warnings, fmt.Sprintf("agent file %s: %v", path, err))
		return Definition{}, false
	}
	fields, lists, body := prompt.Frontmatter(string(data))
	name := strings.TrimSpace(fields["name"])
	if strings.Contains(name, ":") {
		*warnings = append(*warnings, fmt.Sprintf("agent file %s declares name %q, which contains \":\", reserved for plugin-scoped identifiers; skipping it", path, name))
		return Definition{}, false
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), ".md")
	}
	if name == "" {
		return Definition{}, false
	}
	d := Definition{
		Name:        name,
		DisplayName: fields["display_name"],
		Description: fields["description"],
		Model:       fields["model"],
		Thinking:    fields["thinking"],
		Append:      fields["prompt_mode"] == "append",
		Enabled:     !strings.EqualFold(fields["enabled"], "false"),
		Body:        strings.TrimSpace(body),
		Path:        path,
	}
	if d.Description == "" {
		d.Description = name
	}
	if v := fields["max_turns"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			*warnings = append(*warnings, fmt.Sprintf("agent file %s: max_turns %q is not a number of at least 0; ignoring it", path, v))
		} else {
			d.MaxTurns = n
		}
	}
	if _, ok := fields["tools"]; ok {
		d.Tools = parseTools(fields["tools"], lists["tools"])
	}
	d.SkillsMode, d.Skills = parseSkills(fields, lists)
	return d, true
}

func splitList(value string, items []string) []string {
	if items == nil {
		value = strings.TrimSpace(value)
		value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
		items = strings.Split(value, ",")
	}
	var out []string
	for _, it := range items {
		it = strings.Trim(strings.TrimSpace(it), "\"' \t")
		if it != "" {
			out = append(out, it)
		}
	}
	return out
}

var toolAliases = map[string]string{
	"image": "image", "read": "read", "bash": "bash", "edit": "edit", "write": "write", "grep": "grep", "find": "find", "ls": "ls",
	"glob": "find", "multiedit": "edit", "webfetch": "fetch_content", "websearch": "web_search",
	"fetch_content": "fetch_content", "web_search": "web_search",
}

func parseTools(value string, items []string) []string {
	out := []string{}
	if items == nil && strings.TrimSpace(value) == "none" {
		return out
	}
	seen := map[string]bool{}
	for _, it := range splitList(value, items) {
		if it == "*" || strings.EqualFold(it, "all") {
			return []string{"*"}
		}
		if mapped, ok := toolAliases[strings.ToLower(it)]; ok {
			it = mapped
		}
		if !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
	}
	return out
}

func parseSkills(fields map[string]string, lists map[string][]string) (SkillsMode, []string) {
	value, present := fields["skills"]
	items := lists["skills"]
	if !present || (items == nil && (value == "" || value == "true")) {
		return SkillsInherit, nil
	}
	if items == nil && (value == "false" || value == "none") {
		return SkillsNone, nil
	}
	names := splitList(value, items)
	if len(names) == 0 {
		return SkillsNone, nil
	}
	return SkillsList, names
}

// Builtin returns the built-in subagent definitions.
func Builtin() []Definition {
	return []Definition{{
		Name:        "general-purpose",
		DisplayName: "Agent",
		Description: "General-purpose agent for researching complex questions, searching for code, and executing multi-step tasks. When you are searching for a keyword or file and are not confident that you will find the right match in the first few tries use this agent to perform the search for you.",
		Tools:       []string{"*"},
		SkillsMode:  SkillsInherit,
		Append:      true,
		Enabled:     true,
	}}
}

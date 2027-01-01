// Package prompt assembles system prompts from project instructions, skills, and other context.
package prompt

import (
	"cmp"
	_ "embed"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed base.md
var basePrompt string

var instructionNames = []string{"AGENTS.override.md", "AGENTS.md", "CLAUDE.md"}

// Build assembles the system prompt from the given sources and skills.
func Build(s Sources, skills []Skill) string { return Text(Parts(s, skills)) }

// Part is one source of the system prompt: Name says where it comes from,
// Text is its exact share of the prompt, separators included.
type Part struct {
	Name string
	Text string
}

// Text is the system prompt the parts make up.
func Text(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// Parts is Build split by source, for /context: base guidance, tool
// guidance, addendum, each instruction file, the skills index, and cwd.
func Parts(s Sources, skills []Skill) []Part {
	parts := []Part{{Name: "Base guidance", Text: strings.TrimSpace(basePrompt)}}
	add := func(label, tag, content string) {
		if content = strings.TrimSpace(content); content != "" {
			parts = append(parts, Part{Name: label, Text: "\n\n<" + tag + ">\n" + content + "\n</" + tag + ">"})
		}
	}
	add("Tool guidance", "tools", s.ToolGuidance)
	if s.Root != "" {
		add("APPEND_SYSTEM.md", "addendum", readTrimmed(filepath.Join(s.Root, "APPEND_SYSTEM.md")))
	}
	// One part per instruction file; the first carries the section's opening
	// and the last its closing tag.
	var files []Part
	for _, path := range InstructionFiles(s.Root, s.Cwd) {
		if block := InstructionBlocks([]string{path}); block != "" {
			files = append(files, Part{Name: path, Text: "\n\n" + block})
		}
	}
	if len(files) > 0 {
		files[0].Text = "\n\n<project_context>\nProject-specific instructions and guidelines:" + files[0].Text
		files[len(files)-1].Text += "\n</project_context>"
		parts = append(parts, files...)
	}
	add("Skills index", "skills", SkillsSection(skills))
	if s.Cwd != "" {
		add("Environment", "environment", Environment(s.Cwd))
	}
	add("Working directory", "cwd", s.Cwd)
	return parts
}

// Environment describes stable session-start environment facts (platform and
// git repository state) for the system prompt.
func Environment(cwd string) string {
	git := "Not a git repository"
	if branch, _, ok := GitHead(cwd); ok {
		if branch != "" {
			git = "Git repository: yes\nBranch: " + branch
		} else {
			git = "Git repository: yes (detached HEAD)"
		}
	}
	return "Platform: " + runtime.GOOS + "\n" + git
}

func readTrimmed(path string) string {
	data, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// InstructionFiles returns shared global instructions, root instructions, then
// the project's ancestor chain. An empty root excludes both global sources.
func InstructionFiles(root, cwd string) []string {
	seen := map[string]bool{}
	var paths []string
	include := func(path string) bool {
		if readTrimmed(path) == "" {
			return false
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			resolved = path
		}
		if seen[resolved] {
			return true
		}
		seen[resolved] = true
		paths = append(paths, path)
		return true
	}
	if root != "" {
		if home, err := os.UserHomeDir(); err == nil {
			include(filepath.Join(home, ".agents", "AGENTS.md"))
		}
		include(filepath.Join(root, "AGENTS.md"))
	}
	chain := ancestors(cwd)
	for i := len(chain) - 1; i >= 0; i-- {
		for _, name := range instructionNames {
			if include(filepath.Join(chain[i], name)) {
				break
			}
		}
	}
	return paths
}

// InstructionBlocks reads nonempty instruction files and wraps them in project instruction tags.
func InstructionBlocks(paths []string) string {
	var blocks []string
	for _, path := range paths {
		if content := readTrimmed(path); content != "" {
			blocks = append(blocks, "<project_instructions path=\""+escapeAttr(path)+"\">\n"+content+"\n</project_instructions>")
		}
	}
	return strings.Join(blocks, "\n\n")
}

// SkillsSection is the skills index that Build puts inside <skills>. Skills
// stored as <dir>/<name>/SKILL.md are grouped under their dir, so that the
// long path prefix appears once.
func SkillsSection(skills []Skill) string {
	var dirs []string
	grouped := map[string][]string{}
	var other []string
	for _, sk := range skills {
		if sk.Hidden {
			continue
		}
		line := "- " + oneLine(sk.Name) + ": " + oneLine(cmp.Or(sk.PromptDescription, sk.Description))
		if filepath.Base(sk.Path) == "SKILL.md" && filepath.Base(filepath.Dir(sk.Path)) == sk.Name {
			dir := filepath.Dir(filepath.Dir(sk.Path))
			if _, ok := grouped[dir]; !ok {
				dirs = append(dirs, dir)
			}
			grouped[dir] = append(grouped[dir], line)
			continue
		}
		other = append(other, line+" ("+sk.Path+")")
	}
	if len(dirs) == 0 && len(other) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Before a task that matches a skill's description, read its file. Paths inside a skill are relative to its directory.")
	for _, dir := range dirs {
		b.WriteString("\n\nIn " + dir + ", each skill is <name>/SKILL.md:\n" + strings.Join(grouped[dir], "\n"))
	}
	if len(other) > 0 {
		b.WriteString("\n\nOther skills:\n" + strings.Join(other, "\n"))
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

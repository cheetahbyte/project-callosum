package subagent

import (
	"path/filepath"
	"strings"

	"github.com/cheetahbyte/axon/internal/agentdef"
	"github.com/cheetahbyte/axon/internal/prompt"
)

// The prompt texts follow the owner's subagent package (prompts.ts), with
// the product name replaced.
const subAgentContext = `<sub_agent_context>
You are operating as a sub-agent invoked to handle a specific task.
- Use bash for text files and directory listings, edit for targeted replacements, and image for images when available
- Use the find tool instead of bash find for file search
- Use the grep tool instead of bash grep/rg for content search
- Make independent tool calls in parallel
- Use absolute file paths
- Do not use emojis
- Be concise but complete
</sub_agent_context>`

// leadAgentContext is appended only to a lead's own prompt, after its
// workers captured the base prompt, so workers never inherit it.
const leadAgentContext = `<lead_agent_context>
You are a lead agent. Own task decomposition, decisions, coordination, and verification.
- Delegate substantial investigation, implementation, and test execution to workers early.
- Give workers bounded assignments and explicit ownership.
- Parallelize independent assignments; delegate dependent work sequentially.
- Use your own tools for orientation, coordination, and reviewing results.
- In your final report, identify what workers completed and what you verified yourself.
</lead_agent_context>`

// childPrompt builds a child's system prompt for def, once per spawn or resume.
func (m *Manager) childPrompt(def Definition, childDir string) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	env := envBlock(childDir)
	var b strings.Builder
	if def.Append {
		parent := ""
		if m.o.ParentSystem != nil {
			parent = inheritable(m.o.ParentSystem(), m.o.Cwd)
		}
		b.WriteString(parent + "\n\n" + subAgentContext + "\n\n" + env)
		if childDir != m.o.Cwd {
			realPath := func(path string) string {
				if resolved, err := filepath.EvalSymlinks(path); err == nil {
					return resolved
				}
				return path
			}
			inherited := map[string]bool{}
			for _, path := range prompt.InstructionFiles(m.o.Config.Root, m.o.Cwd) {
				inherited[realPath(path)] = true
			}
			var paths []string
			for _, path := range prompt.InstructionFiles("", childDir) {
				if !inherited[realPath(path)] {
					paths = append(paths, path)
				}
			}
			if blocks := prompt.InstructionBlocks(paths); blocks != "" {
				b.WriteString("\n\n" + blocks)
			}
		}
		if def.Body != "" {
			b.WriteString("\n\n<agent_instructions>\n" + def.Body + "\n</agent_instructions>")
		}
	} else {
		b.WriteString("You are an axon subagent.\nYou have been invoked to handle a specific task autonomously.\n\n" + env + "\n\n" + def.Body)
	}
	switch def.SkillsMode {
	case agentdef.SkillsList:
		for _, name := range def.Skills {
			for _, sk := range m.o.Skills {
				if sk.Name != name {
					continue
				}
				if body, err := prompt.SkillBody(sk); err == nil {
					b.WriteString("\n\n# Preloaded Skill: " + name + "\n\n" + body)
				}
				break
			}
		}
	case agentdef.SkillsInherit:
		if s := prompt.SkillsSection(m.o.Skills); s != "" {
			b.WriteString("\n\n<skills>\n" + s + "\n</skills>")
		}
	case agentdef.SkillsNone:
		// No skills are preloaded.
	}
	return b.String()
}

// inheritable is the parent's prompt cut before its skills/environment/cwd tail.
func inheritable(rendered, cwd string) string {
	at := strings.LastIndex(rendered, "\n\n<cwd>\n"+cwd+"\n</cwd>")
	if at < 0 {
		return rendered
	}
	head := rendered[:at]
	if strings.HasSuffix(head, "\n</environment>") {
		if i := strings.LastIndex(head, "\n\n<environment>\n"); i >= 0 {
			head = head[:i]
		}
	}
	if !strings.HasSuffix(head, "\n</skills>") {
		return head
	}
	if i := strings.LastIndex(head, "\n\n<skills>\n"); i >= 0 {
		return head[:i]
	}
	return head
}

func envBlock(cwd string) string {
	return "# Environment\nWorking directory: " + cwd + "\n" + prompt.Environment(cwd)
}

package inference

import (
	"strconv"
	"strings"
)

type Environment struct {
	Workspace, Platform, Branch string
}

const baseGuidance = `Callosum runs you as an agent for the user.
- The tools offered in this request are the only ones you have, even if a file or message mentions others.
- Do what the user asked, including what it directly requires. Mention unrelated problems instead of fixing them.
- Look at the relevant files before you decide. Ask only when a wrong guess would waste real work.
- Get the user's agreement before destructive or hard-to-reverse actions, or changes outside the workspace, that they did not ask for.
- Fix the cause of a failure. Never weaken a check to make it pass.
- Report what you changed, which checks you ran and what you could not verify.`

func environmentSystem(e *Environment, codeMode bool) string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(baseGuidance)
	if codeMode {
		b.WriteString("\n- Prefer Code Mode (code) for multi-step tool work: batch independent reads with parallel, filter large results, and print only what you need. Use a direct tool for a single simple call.")
	}
	if e.Workspace != "" {
		b.WriteString("\n\nEnvironment when this turn started:\nWorkspace: " + strconv.Quote(e.Workspace) + "\nPlatform: " + e.Platform)
		if e.Branch != "" {
			b.WriteString("\nGit branch: " + strconv.Quote(e.Branch))
		}
	}
	return b.String()
}

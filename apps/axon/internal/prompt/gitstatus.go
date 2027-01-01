package prompt

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const gitStatusLimit = 2 * time.Second

// GitChangesContext summarizes the working tree of the repository holding dir as
// "+staged ~modified ?untracked", leaving out zero counts. It is empty for a
// clean tree, and also when git fails or takes longer than two seconds.
func GitChangesContext(parent context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(parent, gitStatusLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain=v1") // #nosec G204 -- invokes fixed git status command in workspace dir
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return ParseGitStatus(string(out))
}

// ParseGitStatus formats the output of `git status --porcelain=v1`. A file
// changed both in the index and in the working tree counts in both; an
// unmerged file counts as modified.
func ParseGitStatus(porcelain string) string {
	var staged, modified, untracked int
	for _, line := range strings.Split(porcelain, "\n") {
		if len(line) < 3 {
			continue
		}
		x, y := line[0], line[1]
		switch {
		case x == '?':
			untracked++
		case x == '!':
		case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
			modified++
		default:
			if x != ' ' {
				staged++
			}
			if y != ' ' {
				modified++
			}
		}
	}
	var parts []string
	if staged > 0 {
		parts = append(parts, fmt.Sprintf("+%d", staged))
	}
	if modified > 0 {
		parts = append(parts, fmt.Sprintf("~%d", modified))
	}
	if untracked > 0 {
		parts = append(parts, fmt.Sprintf("?%d", untracked))
	}
	return strings.Join(parts, " ")
}

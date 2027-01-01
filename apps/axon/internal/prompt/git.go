package prompt

import (
	"os"
	"path/filepath"
	"strings"
)

// GitHead reads HEAD of the repository that holds dir, following a
// worktree's .git file: the branch name, or for a detached HEAD the commit.
// repo is false when no directory up to the root has a .git.
func GitHead(dir string) (branch, commit string, repo bool) {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		dotGit := filepath.Join(d, ".git")
		info, err := os.Stat(dotGit)
		if err != nil {
			if filepath.Dir(d) == d {
				return "", "", false
			}
			continue
		}
		gitDir := dotGit
		if !info.IsDir() {
			data, err := os.ReadFile(dotGit)
			if err != nil {
				return "", "", true
			}
			target := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
			if !filepath.IsAbs(target) {
				target = filepath.Join(d, target)
			}
			gitDir = target
		}
		data, err := os.ReadFile(filepath.Join(gitDir, "HEAD")) // #nosec G304,G703 -- path is derived from the repository root; reading it is the tool's purpose
		if err != nil {
			return "", "", true
		}
		head := strings.TrimSpace(string(data))
		if ref, ok := strings.CutPrefix(head, "ref: "); ok {
			return strings.TrimPrefix(ref, "refs/heads/"), "", true
		}
		return "", head, true
	}
}

package prompt

import (
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

const pullRequestLimit = 10 * time.Second

// PullRequest is the open pull request of the current branch; the zero value
// means none.
type PullRequest struct {
	Number int
	URL    string
}

// OpenPullRequestContext asks the GitHub CLI for the open pull request of the branch
// checked out in dir. It is the zero value when gh is missing, not logged in,
// finds no pull request or only a closed or merged one, or takes longer than
// ten seconds.
func OpenPullRequestContext(parent context.Context, dir string) PullRequest {
	ctx, cancel := context.WithTimeout(parent, pullRequestLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "view", "--json", "number,url,state")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GH_PROMPT_DISABLED=1", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return PullRequest{}
	}
	return ParsePullRequest(out)
}

// ParsePullRequest reads the JSON of `gh pr view --json number,url,state`.
func ParsePullRequest(data []byte) PullRequest {
	var v struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		State  string `json:"state"`
	}
	if json.Unmarshal(data, &v) != nil || v.State != "OPEN" || v.Number <= 0 {
		return PullRequest{}
	}
	return PullRequest{Number: v.Number, URL: v.URL}
}

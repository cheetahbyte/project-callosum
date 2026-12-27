package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	githubEndpoint  = "https://api.github.com/graphql"
	githubTimeout   = 15 * time.Second
	githubMaxAnswer = 1 << 20
	githubQueryText = `query($owner: String!, $name: String!, $head: GitObjectID!) {
  repository(owner: $owner, name: $name) {
    nameWithOwner
    object(oid: $head) {
      ... on Commit {
        associatedPullRequests(first: 50) {
          pageInfo { hasNextPage }
          nodes {
            id merged headRefOid baseRefName
            baseRepository { nameWithOwner }
            mergeCommit {
              oid
              signature { isValid wasSignedByGitHub }
              parents(first: 1) {
                totalCount
                nodes { associatedPullRequests(first: 50) { pageInfo { hasNextPage } nodes { id } } }
              }
            }
          }
        }
      }
    }
  }
}`
)

var (
	errGitHub           = errors.New("GitHub gave no usable answer")
	errGitHubCredential = errors.New("no GitHub login is available")
)

type (
	githubRepository struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	githubPulls struct {
		PageInfo struct {
			HasNextPage *bool `json:"hasNextPage"`
		} `json:"pageInfo"`
		Nodes []githubPullRequest `json:"nodes"`
	}
	githubPullRequest struct {
		ID             string           `json:"id"`
		Merged         bool             `json:"merged"`
		HeadRefOid     string           `json:"headRefOid"`
		BaseRefName    string           `json:"baseRefName"`
		BaseRepository githubRepository `json:"baseRepository"`
		MergeCommit    githubCommit     `json:"mergeCommit"`
	}
	githubCommit struct {
		OID       string `json:"oid"`
		Signature struct {
			IsValid           bool `json:"isValid"`
			WasSignedByGitHub bool `json:"wasSignedByGitHub"`
		} `json:"signature"`
		Parents struct {
			TotalCount int `json:"totalCount"`
			Nodes      []struct {
				AssociatedPullRequests githubPulls `json:"associatedPullRequests"`
			} `json:"nodes"`
		} `json:"parents"`
	}
	githubAnswer struct {
		Errors []json.RawMessage `json:"errors"`
		Data   struct {
			Repository *struct {
				githubRepository
				Object *struct {
					AssociatedPullRequests githubPulls `json:"associatedPullRequests"`
				} `json:"object"`
			} `json:"repository"`
		} `json:"data"`
	}
)

// GitHubSquashProof is a SquashLookup that reads github.com as the user of
// GH_TOKEN, GITHUB_TOKEN or an installed gh, in that order. Errors never carry
// the credential or what GitHub or gh answered.
func GitHubSquashProof(ctx context.Context, query SquashQuery) ([]SquashProof, error) {
	return githubProvider{credential: githubCredential}.lookup(ctx, query)
}

type githubProvider struct {
	transport  http.RoundTripper
	credential func(context.Context) (string, error)
}

func (g githubProvider) lookup(ctx context.Context, q SquashQuery) ([]SquashProof, error) {
	full, onGitHub := strings.CutPrefix(q.Repository, "github.com/")
	owner, name, named := strings.Cut(full, "/")
	if !onGitHub || !named || owner == "" || name == "" || strings.Contains(name, "/") || q.Branch == "" || !commitID(q.Head) {
		return nil, errors.New("the squash query is not exact")
	}
	limited, cancel := context.WithTimeout(ctx, githubTimeout)
	defer cancel()
	token, err := g.credential(limited)
	if err != nil {
		return nil, githubFailure(ctx, errGitHubCredential)
	}
	answer, err := g.ask(limited, token, map[string]string{"owner": owner, "name": name, "head": q.Head})
	if err != nil {
		return nil, githubFailure(ctx, errGitHub)
	}
	repository := answer.Data.Repository
	if repository == nil || !strings.EqualFold(repository.NameWithOwner, full) {
		return nil, errGitHub
	}
	if repository.Object == nil {
		return nil, nil
	}
	return repository.Object.AssociatedPullRequests.proofs(q.Head)
}

func githubFailure(ctx context.Context, failure error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return failure
}

func githubCredential(ctx context.Context) (string, error) {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token := os.Getenv(name); token != "" {
			return token, nil
		}
	}
	return ghCredential(ctx, []string{"/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin", "/usr/bin"})
}

// ghCredential asks the first gh in dirs. It ignores PATH, which can name a
// directory a project writes to, and runs outside any repository with only the
// environment gh needs to find its login.
func ghCredential(ctx context.Context, dirs []string) (string, error) {
	for _, dir := range dirs {
		path := filepath.Join(dir, "gh")
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		cmd := exec.CommandContext(ctx, path, "auth", "token", "--hostname", "github.com") //nolint:gosec // G204: fixed install directories and arguments.
		cmd.Dir = string(filepath.Separator)
		cmd.WaitDelay = time.Second
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_TELEMETRY=false"}
		for _, name := range []string{"HOME", "USER", "LOGNAME", "GH_CONFIG_DIR", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
			if value, ok := os.LookupEnv(name); ok {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
		}
		out, err := cmd.Output()
		token := strings.TrimSpace(string(out))
		if err != nil || token == "" || len(strings.Fields(token)) != 1 {
			return "", errGitHubCredential
		}
		return token, nil
	}
	return "", errGitHubCredential
}

func (g githubProvider) ask(ctx context.Context, token string, variables map[string]string) (githubAnswer, error) {
	var answer githubAnswer
	body, err := json.Marshal(map[string]any{"query": githubQueryText, "variables": variables})
	if err != nil {
		return answer, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubEndpoint, bytes.NewReader(body))
	if err != nil {
		return answer, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "callosum")
	client := &http.Client{
		Transport:     g.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return answer, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, githubMaxAnswer+1))
	if err != nil {
		return answer, err
	}
	if res.StatusCode != http.StatusOK || len(data) > githubMaxAnswer || json.Unmarshal(data, &answer) != nil || len(answer.Errors) > 0 {
		return githubAnswer{}, errGitHub
	}
	return answer, nil
}

func (p githubPulls) complete() bool {
	return p.PageInfo.HasNextPage != nil && !*p.PageInfo.HasNextPage
}

func (p githubPulls) proofs(head string) ([]SquashProof, error) {
	if !p.complete() {
		return nil, errGitHub
	}
	var out []SquashProof
	for _, pull := range p.Nodes {
		if pull.Merged && pull.HeadRefOid == head {
			out = append(out, SquashProof{
				Squashed: pull.squashed(), Head: pull.HeadRefOid, BaseRepository: "github.com/" + pull.BaseRepository.NameWithOwner,
				BaseBranch: pull.BaseRefName, MergeCommit: pull.MergeCommit.OID,
			})
		}
	}
	return out, nil
}

// squashed infers the merge method, which GitHub does not report. GitHub signs
// the commit of a squash but not those of a rebase; a merge has two parents.
// The parent check also refuses a rebase of several commits that is signed.
func (p githubPullRequest) squashed() bool {
	c := p.MergeCommit
	if p.ID == "" || !c.Signature.IsValid || !c.Signature.WasSignedByGitHub || c.Parents.TotalCount != 1 || len(c.Parents.Nodes) != 1 {
		return false
	}
	before := c.Parents.Nodes[0].AssociatedPullRequests
	if !before.complete() {
		return false
	}
	for _, pull := range before.Nodes {
		if pull.ID == "" || pull.ID == p.ID {
			return false
		}
	}
	return true
}

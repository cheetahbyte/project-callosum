package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const githubFixtureBearer = "fixture-bearer"

type githubTransport func(*http.Request) (*http.Response, error)

func (f githubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func githubReply(status int, body string) githubTransport {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
}

type object = map[string]any

func githubPull(f squashFixture) object {
	return object{
		"id": "PR_1", "merged": true, "headRefOid": f.tip, "baseRefName": "main",
		"baseRepository": object{"nameWithOwner": "Example/Project"},
		"mergeCommit": object{
			"oid":       f.squash,
			"signature": object{"isValid": true, "wasSignedByGitHub": true},
			"parents": object{"totalCount": 1, "nodes": []any{object{
				"associatedPullRequests": object{"nodes": []any{object{"id": "PR_0"}}, "pageInfo": object{"hasNextPage": false}},
			}}},
		},
	}
}

func githubAnswer(t *testing.T, more bool, pulls ...object) string {
	t.Helper()
	body, err := json.Marshal(object{"data": object{"repository": object{
		"nameWithOwner": "Example/Project",
		"object":        object{"associatedPullRequests": object{"nodes": pulls, "pageInfo": object{"hasNextPage": more}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func within(o object, keys ...string) object {
	for _, key := range keys {
		o, _ = o[key].(object)
	}
	return o
}

func TestGitHubSquashProofProvesAnExactSquashMerge(t *testing.T) {
	f := newSquash(t)
	another := githubPull(f)
	another["id"], another["headRefOid"] = "PR_2", f.squash
	open := githubPull(f)
	open["id"], open["merged"], open["mergeCommit"] = "PR_3", false, nil
	answer := githubReply(http.StatusOK, githubAnswer(t, false, another, open, githubPull(f)))
	var calls atomic.Int32
	report := inspectCleanup(t, f.repo, workspace.GitHubLookup(githubTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		var sent struct {
			Query     string            `json:"query"`
			Variables map[string]string `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		if r.Method != http.MethodPost || r.URL.String() != "https://api.github.com/graphql" || r.Header.Get("Authorization") != "Bearer "+githubFixtureBearer {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		if !strings.HasPrefix(sent.Query, "query") || strings.Contains(sent.Query, githubFixtureBearer) {
			t.Errorf("query = %s", sent.Query)
		}
		if v := sent.Variables; v["owner"] != "example" || v["name"] != "project" || v["head"] != f.tip {
			t.Errorf("variables = %v", v)
		}
		return answer(r)
	}), githubFixtureBearer))
	got := checkoutAt(t, report, f.path)
	if got.Merge.State != workspace.MergeProven || got.Merge.Evidence != workspace.EvidenceSquash || got.Merge.Commit != f.squash || len(got.Blockers) != 0 {
		t.Errorf("checkout = %+v", got)
	}
	if calls.Load() != 1 {
		t.Errorf("requests = %d", calls.Load())
	}
}

func TestGitHubSquashProofRefusesEverythingElse(t *testing.T) {
	f := newSquash(t)
	unreachable := f.git("commit-tree", "-p", "main", "-m", "elsewhere", "main^{tree}")
	with := func(change func(object)) http.RoundTripper {
		p := githubPull(f)
		change(p)
		return githubReply(http.StatusOK, githubAnswer(t, false, p))
	}
	valid := githubAnswer(t, false, githubPull(f))
	for name, transport := range map[string]http.RoundTripper{
		"unpushed head":       githubReply(http.StatusOK, `{"data":{"repository":{"nameWithOwner":"Example/Project","object":null}}}`),
		"no pull request":     githubReply(http.StatusOK, githubAnswer(t, false)),
		"two pull requests":   githubReply(http.StatusOK, githubAnswer(t, false, githubPull(f), githubPull(f))),
		"unread results":      githubReply(http.StatusOK, githubAnswer(t, true, githubPull(f))),
		"unknown pages":       githubReply(http.StatusOK, strings.ReplaceAll(valid, "hasNextPage", "omitted")),
		"not merged":          with(func(p object) { p["merged"] = false }),
		"another head":        with(func(p object) { p["headRefOid"] = f.squash }),
		"another base branch": with(func(p object) { p["baseRefName"] = "release" }),
		"another base":        with(func(p object) { p["baseRepository"] = object{"nameWithOwner": "fork/project"} }),
		"deleted base":        with(func(p object) { p["baseRepository"] = nil }),
		"no merge commit":     with(func(p object) { p["mergeCommit"] = nil }),
		"unreachable result":  with(func(p object) { within(p, "mergeCommit")["oid"] = unreachable }),
		"merge commit":        with(func(p object) { within(p, "mergeCommit", "parents")["totalCount"] = 2 }),
		"unsigned rebase":     with(func(p object) { within(p, "mergeCommit")["signature"] = nil }),
		"signed by a user":    with(func(p object) { within(p, "mergeCommit", "signature")["wasSignedByGitHub"] = false }),
		"invalid signature":   with(func(p object) { within(p, "mergeCommit", "signature")["isValid"] = false }),
		"signed rebase":       githubReply(http.StatusOK, strings.ReplaceAll(valid, "PR_0", "PR_1")),
		"missing identity":    with(func(p object) { delete(p, "id") }),
		"renamed repository":  githubReply(http.StatusOK, strings.Replace(valid, `"repository":{"nameWithOwner":"Example/Project"`, `"repository":{"nameWithOwner":"Example/Renamed"`, 1)),
		"no repository":       githubReply(http.StatusOK, `{"data":{"repository":null}}`),
		"partial answer":      githubReply(http.StatusOK, strings.TrimSuffix(valid, "}")+`,"errors":[{"message":"partial"}]}`),
		"trailing data":       githubReply(http.StatusOK, valid+"{}"),
		"malformed answer":    githubReply(http.StatusOK, "{"),
		"oversized answer":    githubReply(http.StatusOK, valid+strings.Repeat(" ", 2<<20)),
		"unauthorized":        githubReply(http.StatusUnauthorized, valid),
		"rate limited":        githubReply(http.StatusForbidden, valid),
	} {
		t.Run(name, func(t *testing.T) {
			got := checkoutAt(t, inspectCleanup(t, f.repo, workspace.GitHubLookup(transport, githubFixtureBearer)), f.path)
			if got.Merge.State == workspace.MergeProven || !hasBlocker(got, workspace.BlockSquashUnproven) {
				t.Errorf("checkout = %+v", got)
			}
		})
	}
	t.Run("tip advanced by an empty commit", func(t *testing.T) {
		runGit(t, f.path, "commit", "-q", "--allow-empty", "-m", "later")
		got := checkoutAt(t, inspectCleanup(t, f.repo, workspace.GitHubLookup(githubReply(http.StatusOK, valid), githubFixtureBearer)), f.path)
		if got.Merge.State == workspace.MergeProven || !hasBlocker(got, workspace.BlockSquashUnproven) {
			t.Errorf("checkout = %+v", got)
		}
	})
}

func githubQuery() workspace.SquashQuery {
	return workspace.SquashQuery{Repository: fixtureRepository, Branch: "main", Head: strings.Repeat("a", 40)}
}

func TestGitHubSquashProofFailsWithoutLeaking(t *testing.T) {
	const detail = "PRIVATE_PROVIDER_DETAIL"
	for name, transport := range map[string]http.RoundTripper{
		"transport": githubTransport(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New(detail + r.Header.Get("Authorization"))
		}),
		"status":  githubReply(http.StatusUnauthorized, detail+githubFixtureBearer),
		"graphql": githubReply(http.StatusOK, `{"errors":[{"message":"`+detail+githubFixtureBearer+`"}]}`),
	} {
		t.Run(name, func(t *testing.T) {
			proofs, err := workspace.GitHubLookup(transport, githubFixtureBearer)(t.Context(), githubQuery())
			if err == nil || len(proofs) != 0 {
				t.Fatalf("proofs = %+v, error = %v", proofs, err)
			}
			if text := err.Error(); strings.Contains(text, detail) || strings.Contains(text, githubFixtureBearer) {
				t.Errorf("error = %v", err)
			}
		})
	}
}

func TestGitHubSquashProofFollowsNoRedirect(t *testing.T) {
	var calls atomic.Int32
	lookup := workspace.GitHubLookup(githubTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://api.github.com/elsewhere"}},
			Body: http.NoBody, Request: r,
		}, nil
	}), githubFixtureBearer)
	if _, err := lookup(t.Context(), githubQuery()); err == nil || calls.Load() != 1 {
		t.Errorf("error = %v, requests = %d", err, calls.Load())
	}
}

func TestGitHubSquashProofSendsNothingForAnInexactQuery(t *testing.T) {
	lookup := workspace.GitHubLookup(githubTransport(func(*http.Request) (*http.Response, error) {
		t.Error("a request was sent")
		return nil, errors.New("unexpected")
	}), githubFixtureBearer)
	for name, change := range map[string]func(*workspace.SquashQuery){
		"another host":     func(q *workspace.SquashQuery) { q.Repository = "example.com/example/project" },
		"no name":          func(q *workspace.SquashQuery) { q.Repository = "github.com/example" },
		"nested name":      func(q *workspace.SquashQuery) { q.Repository += "/more" },
		"abbreviated head": func(q *workspace.SquashQuery) { q.Head = "aaaaaaa" },
		"no branch":        func(q *workspace.SquashQuery) { q.Branch = "" },
	} {
		t.Run(name, func(t *testing.T) {
			q := githubQuery()
			change(&q)
			if _, err := lookup(t.Context(), q); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestGitHubSquashProofStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	lookup := workspace.GitHubLookup(githubTransport(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	}), githubFixtureBearer)
	if _, err := lookup(ctx, githubQuery()); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
}

var _ workspace.SquashLookup = workspace.GitHubSquashProof

func TestGitHubSquashProofStopsBeforeAnyRequest(t *testing.T) {
	t.Setenv("GH_TOKEN", githubFixtureBearer)
	inexact := githubQuery()
	inexact.Head = "main"
	if _, err := workspace.GitHubSquashProof(t.Context(), inexact); err == nil {
		t.Error("an inexact query was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := workspace.GitHubSquashProof(ctx, githubQuery()); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
}

func TestGitHubCredentialPrefersTheEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "second")
	if got, err := workspace.GitHubCredential(t.Context()); err != nil || got != "second" {
		t.Errorf("credential = %q, %v", got, err)
	}
	t.Setenv("GH_TOKEN", "first")
	if got, err := workspace.GitHubCredential(t.Context()); err != nil || got != "first" {
		t.Errorf("credential = %q, %v", got, err)
	}
}

func fakeGH(t *testing.T, script string) string {
	t.Helper()
	dir := realDir(t)
	writeFile(t, filepath.Join(dir, "gh"), "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(filepath.Join(dir, "gh"), 0o700); err != nil { //nolint:gosec // G302: the fixture must be executable.
		t.Fatal(err)
	}
	return dir
}

func TestGHCredentialRunsIsolated(t *testing.T) {
	planted := fakeGH(t, "echo planted")
	home := realDir(t)
	t.Chdir(planted)
	t.Setenv("PATH", planted+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	for _, name := range []string{"GH_HOST", "GH_REPO", "GH_DEBUG", "GIT_DIR", "GIT_CONFIG_GLOBAL", "PRIVATE_SETTING"} {
		t.Setenv(name, "leaked")
	}
	dir := fakeGH(t, `{ echo "$*"; pwd; env; } > "$HOME/seen"; echo fixture`)
	if got, err := workspace.GHCredential(t.Context(), realDir(t), dir); err != nil || got != "fixture" {
		t.Fatalf("credential = %q, %v", got, err)
	}
	data, err := os.ReadFile(filepath.Join(home, "seen")) //nolint:gosec // G304: a file in the test's own directory.
	if err != nil {
		t.Fatal(err)
	}
	seen := string(data)
	if !strings.HasPrefix(seen, "auth token --hostname github.com\n/\n") || strings.Contains(seen, "leaked") || strings.Contains(seen, planted) {
		t.Errorf("gh saw:\n%s", seen)
	}
	if _, err := workspace.GHCredential(t.Context(), realDir(t)); err == nil {
		t.Error("a gh outside the given directories was used")
	}
}

func TestGHCredentialRefusesUnusableOutput(t *testing.T) {
	for name, script := range map[string]string{
		"logged out": "echo PRIVATE_DETAIL >&2; exit 1",
		"failed":     "echo PRIVATE_DETAIL; exit 1",
		"empty":      "exit 0",
		"several":    "echo PRIVATE_DETAIL more",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := workspace.GHCredential(t.Context(), fakeGH(t, script))
			if err == nil || got != "" || strings.Contains(err.Error(), "PRIVATE_DETAIL") {
				t.Errorf("credential = %q, %v", got, err)
			}
		})
	}
}

package workspace_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

// repo is a temporary synthetic Git repository.
type repo struct {
	t   *testing.T
	dir string
}

// gitEnv isolates fixture Git commands from the developer's configuration.
var gitEnv = []string{
	"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
	"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := tryGit(t, dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// tryGit runs a fixture git command; unlike runGit it is safe off the test
// goroutine.
func tryGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "commit.gpgsign=false"}, args...)...) //nolint:gosec // Fixture git with test-controlled arguments.
	cmd.Env = append(os.Environ(), gitEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	r := &repo{t: t, dir: realDir(t)}
	runGit(t, r.dir, "init", "-q", "-b", "main")
	r.commit("README.md", "one\n")
	return r
}

func (r *repo) git(args ...string) string { r.t.Helper(); return runGit(r.t, r.dir, args...) }

// commit writes name in the source checkout and commits it.
func (r *repo) commit(name, content string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.dir, name), content)
	r.git("add", "--", name)
	r.git("commit", "-q", "-m", "change "+name)
}

// snapshot captures the observable state of the source checkout.
func (r *repo) snapshot() string {
	r.t.Helper()
	return strings.Join([]string{
		r.git("rev-parse", "HEAD"), r.git("symbolic-ref", "HEAD"),
		r.git("status", "--porcelain=v1", "--untracked-files=all", "--ignored"),
		r.git("for-each-ref", "--format=%(refname) %(objectname)"),
		r.git("ls-files", "--stage"), readFile(r.t, filepath.Join(r.dir, "README.md")),
	}, "\n")
}

func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // Path belongs to the test fixture.
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func provision(t *testing.T, r *repo, revision string) workspace.Linked {
	t.Helper()
	ws, err := workspace.Provision(t.Context(), r.dir, revision, filepath.Join(realDir(t), "workspaces"))
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestProvisionChecksOutExactRevisionAndKeepsBase(t *testing.T) {
	r := newRepo(t)
	old := r.git("rev-parse", "HEAD")
	r.commit("README.md", "two\n")

	ws := provision(t, r, old[:10])
	if ws.Base != old {
		t.Fatalf("base = %q, want full commit %q", ws.Base, old)
	}
	if got := readFile(t, filepath.Join(ws.Path, "README.md")); got != "one\n" {
		t.Fatalf("workspace README = %q, want the old revision", got)
	}
	if head := runGit(t, ws.Path, "rev-parse", "HEAD"); head != old {
		t.Fatalf("workspace HEAD = %q, want %q", head, old)
	}
	if _, err := tryGit(t, ws.Path, "symbolic-ref", "-q", "HEAD"); err == nil {
		t.Fatal("workspace HEAD is on a branch, want detached")
	}
	if status := runGit(t, ws.Path, "status", "--porcelain=v1", "--untracked-files=all", "--ignored"); status != "" {
		t.Fatalf("new workspace is not clean:\n%s", status)
	}
}

// The new workspace is a linked worktree that the source repository lists,
// which is how a client finds and selects it.
func TestProvisionedWorkspaceIsListedAsALinkedWorktree(t *testing.T) {
	r := newRepo(t)
	ws := provision(t, r, "")
	if top := runGit(t, ws.Path, "rev-parse", "--show-toplevel"); top != ws.Path {
		t.Fatalf("workspace top level = %q, want %q", top, ws.Path)
	}
	if !filepath.IsAbs(ws.Path) || filepath.Base(ws.Path) != ws.ID || ws.ID == "" {
		t.Fatalf("workspace = %+v, want an absolute path named by its ID", ws)
	}
	list := r.git("worktree", "list", "--porcelain")
	if !strings.Contains(list, "worktree "+ws.Path+"\n") {
		t.Fatalf("source does not list the workspace:\n%s", list)
	}
}

func TestProvisionDefaultsToHeadAndLeavesSourceUnchanged(t *testing.T) {
	r := newRepo(t)
	writeFile(t, filepath.Join(r.dir, "notes.txt"), "user work in progress\n")
	writeFile(t, filepath.Join(r.dir, "README.md"), "uncommitted edit\n")
	before := r.snapshot()

	ws := provision(t, r, "")
	if ws.Base != r.git("rev-parse", "HEAD") {
		t.Fatalf("base = %q, want source HEAD", ws.Base)
	}
	if exists(t, filepath.Join(ws.Path, "notes.txt")) {
		t.Fatal("untracked source file leaked into the workspace")
	}
	if got := readFile(t, filepath.Join(ws.Path, "README.md")); got != "one\n" {
		t.Fatalf("workspace README = %q, want the committed file, not the source's edit", got)
	}
	if after := r.snapshot(); after != before {
		t.Fatalf("source changed by provisioning:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if branches := r.git("branch", "--list", "--format=%(refname)"); branches != "refs/heads/main" {
		t.Fatalf("branches = %q, want only main", branches)
	}
}

func TestWorkspacesAreIndependentSimultaneousWritableCheckouts(t *testing.T) {
	r := newRepo(t)
	a, b := provision(t, r, "HEAD"), provision(t, r, "HEAD")
	if a.Path == b.Path || a.ID == b.ID {
		t.Fatalf("workspaces share identity: %+v %+v", a, b)
	}

	// Each workspace writes and commits at the same time as the other.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for _, ws := range []workspace.Linked{a, b} {
		wg.Go(func() {
			for _, err := range []error{
				os.WriteFile(filepath.Join(ws.Path, ws.ID+".txt"), []byte(ws.ID), 0o600),
				os.WriteFile(filepath.Join(ws.Path, "README.md"), []byte(ws.ID), 0o600),
			} {
				if err != nil {
					errs <- err
					return
				}
			}
			if _, err := tryGit(t, ws.Path, "add", "-A"); err != nil {
				errs <- err
				return
			}
			if _, err := tryGit(t, ws.Path, "commit", "-q", "-m", "work in "+ws.ID); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for _, pair := range [][2]workspace.Linked{{a, b}, {b, a}} {
		self, other := pair[0], pair[1]
		if got := readFile(t, filepath.Join(self.Path, "README.md")); got != self.ID {
			t.Fatalf("%s README = %q, want its own edit", self.ID, got)
		}
		if exists(t, filepath.Join(self.Path, other.ID+".txt")) {
			t.Fatalf("%s sees a file written in %s", self.ID, other.ID)
		}
		if got := runGit(t, self.Path, "show", "HEAD:README.md"); got != self.ID {
			t.Fatalf("%s committed README %q, want its own edit", self.ID, got)
		}
	}
	if runGit(t, a.Path, "rev-parse", "HEAD") == runGit(t, b.Path, "rev-parse", "HEAD") {
		t.Fatal("independent commits share a HEAD")
	}
	if got := readFile(t, filepath.Join(r.dir, "README.md")); got != "one\n" {
		t.Fatalf("source README = %q, want unchanged", got)
	}
}

func TestProvisionRefusesBadInput(t *testing.T) {
	r := newRepo(t)
	root := filepath.Join(realDir(t), "workspaces")
	for name, call := range map[string]func() error{
		"unknown revision": func() error { _, err := workspace.Provision(t.Context(), r.dir, "no-such-rev", root); return err },
		"option revision":  func() error { _, err := workspace.Provision(t.Context(), r.dir, "--orphan", root); return err },
		"not a repository": func() error { _, err := workspace.Provision(t.Context(), realDir(t), "HEAD", root); return err },
		"relative root":    func() error { _, err := workspace.Provision(t.Context(), r.dir, "HEAD", "workspaces"); return err },
		"root in source": func() error {
			_, err := workspace.Provision(t.Context(), r.dir, "HEAD", filepath.Join(r.dir, "ws"))
			return err
		},
		"root in source from its Git directory": func() error {
			_, err := workspace.Provision(t.Context(), filepath.Join(r.dir, ".git"), "HEAD", filepath.Join(r.dir, "ws"))
			return err
		},
		"root in Git directory": func() error {
			_, err := workspace.Provision(t.Context(), r.dir, "HEAD", filepath.Join(r.dir, ".git", "ws"))
			return err
		},
		"root through a link into source": func() error {
			link := filepath.Join(realDir(t), "link")
			if err := os.Symlink(r.dir, link); err != nil {
				t.Fatal(err)
			}
			_, err := workspace.Provision(t.Context(), r.dir, "HEAD", filepath.Join(link, "ws"))
			return err
		},
		"root in source in another letter case": func() error {
			parent := filepath.Dir(r.dir)
			source := filepath.Join(filepath.Dir(parent), strings.ToUpper(filepath.Base(parent)), filepath.Base(r.dir))
			if a, err := os.Stat(source); err != nil || !sameFile(t, a, r.dir) {
				return errors.New("case-sensitive file system: nothing to test")
			}
			_, err := workspace.Provision(t.Context(), r.dir, "HEAD", filepath.Join(source, "ws"))
			return err
		},
	} {
		before := r.snapshot()
		if err := call(); err == nil {
			t.Errorf("%s: Provision succeeded", name)
		}
		if r.snapshot() != before || exists(t, filepath.Join(r.dir, "ws")) || exists(t, filepath.Join(r.dir, ".git", "ws")) {
			t.Fatalf("%s: refused provisioning changed the source", name)
		}
	}
	if list := r.git("worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Fatalf("refusals registered worktrees:\n%s", list)
	}
}

func sameFile(t *testing.T, info os.FileInfo, path string) bool {
	t.Helper()
	other, err := os.Stat(path)
	return err == nil && os.SameFile(info, other)
}

func TestAmbientGitStateHasNoEffect(t *testing.T) {
	r := newRepo(t)
	other := newRepo(t)
	marker := filepath.Join(realDir(t), "hook-ran")
	hooks := filepath.Join(r.dir, ".git", "hooks")
	writeFile(t, filepath.Join(hooks, "post-checkout"), "#!/bin/sh\ntouch '"+marker+"'\n")
	if err := os.Chmod(filepath.Join(hooks, "post-checkout"), 0o700); err != nil { //nolint:gosec // The fixture hook must be executable to prove it does not run.
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(other.dir, ".git"))
	t.Setenv("GIT_WORK_TREE", other.dir)

	ws := provision(t, r, "HEAD")
	if exists(t, marker) {
		t.Fatal("repository hook ran during provisioning")
	}
	if ws.Repository != filepath.Join(r.dir, ".git") {
		t.Fatalf("repository = %q, want the source's", ws.Repository)
	}
	if strings.Contains(runGit(t, other.dir, "worktree", "list", "--porcelain"), ws.Path) {
		t.Fatal("GIT_DIR redirected provisioning to another repository")
	}
}

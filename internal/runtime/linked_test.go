package runtime_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// fixtureGit runs git in dir, isolated from the developer's configuration.
func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "commit.gpgsign=false"}, args...)...) //nolint:gosec // Fixture git with test-controlled arguments.
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commitFixture makes dir a synthetic repository with one commit.
func commitFixture(t *testing.T, dir string) {
	t.Helper()
	fixtureGit(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, dir, "add", "README.md")
	fixtureGit(t, dir, "commit", "-q", "-m", "initial")
}

// While an agent run works in a checkout, the runtime creates a second,
// clean linked checkout of the same commit under its data directory. A
// second agent run there is admitted and writes only there, and its
// conversation belongs to that checkout, not the busy one.
func TestCreatedWorkspaceTakesASecondAssignmentWhileTheSourceIsBusy(t *testing.T) {
	rt, source, dataDir := host(t, runtime.Seams{})
	commitFixture(t, source)
	head := fixtureGit(t, source, "rev-parse", "HEAD")
	g := lifeNewGate()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch lastText(req) {
		case lifeHold:
			g.hold()
			return answer("held done")
		case "write there":
			return calls(callBlock("w1", "write", `{"path":"second.txt","content":"second assignment\n"}`))
		}
		return answer("written")
	})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	live := run.seen.accepted(t)

	created, err := rt.CreateWorkspace(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if created.Version != runtime.ReadVersion || created.Base != head || created.Source != source {
		t.Fatalf("created = %+v, want version %d, base %s, source %s", created, runtime.ReadVersion, head, source)
	}
	root, err := filepath.EvalSymlinks(filepath.Join(dataDir, "workspaces"))
	if err != nil || filepath.Dir(created.Path) != root {
		t.Fatalf("path = %s, want a directory in %s (%v)", created.Path, root, err)
	}
	if status := fixtureGit(t, created.Path, "status", "--porcelain", "--untracked-files=all", "--ignored"); status != "" {
		t.Fatalf("the created workspace is not clean:\n%s", status)
	}

	second := runtime.New(runtime.Options{DataDir: dataDir, Workspace: created.Path})
	_, accepted := lifeComplete(t, second, runtime.Request{Prompt: "write there", Model: gateway.model()})
	if b, err := os.ReadFile(filepath.Join(created.Path, "second.txt")); err != nil || string(b) != "second assignment\n" {
		t.Fatalf("second.txt in the created workspace = %q, %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(source, "second.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the second assignment wrote into the busy source: %v", err)
	}
	if list, err := second.Conversations(t.Context()); err != nil || len(list) != 1 || list[0].ID != accepted.ConversationID {
		t.Errorf("created workspace conversations = %+v, %v; want only %s", list, err, accepted.ConversationID)
	}
	if list, err := rt.Conversations(t.Context()); err != nil || len(list) != 1 || list[0].ID != live.ConversationID {
		t.Errorf("source conversations = %+v, %v; want only the live one", list, err)
	}

	if done, err := run.finish(t, g); err != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, err)
	}
	if status := fixtureGit(t, source, "status", "--porcelain", "--untracked-files=all", "--ignored"); status != "" {
		t.Errorf("the source checkout changed:\n%s", status)
	}
}

// A workspace given through a symbolic link is created from, and named as,
// the directory it resolves to, the key its conversations are bound to.
func TestCreateWorkspaceNamesTheResolvedSource(t *testing.T) {
	_, source, dataDir := host(t, runtime.Seams{})
	commitFixture(t, source)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	created, err := runtime.New(runtime.Options{DataDir: dataDir, Workspace: link}).CreateWorkspace(t.Context(), "HEAD")
	if err != nil || created.Source != source {
		t.Fatalf("created = %+v, %v; want source %s", created, err, source)
	}
}

// A workspace that is not in a Git repository, or a runtime without a
// usable data directory, creates nothing.
func TestCreateWorkspaceRefusesWithoutRepositoryOrDataDir(t *testing.T) {
	rt, source, dataDir := host(t, runtime.Seams{})
	if _, err := rt.CreateWorkspace(t.Context(), ""); err == nil {
		t.Fatal("created a workspace from a directory outside any repository")
	}
	if entries, err := os.ReadDir(filepath.Join(dataDir, "workspaces")); len(entries) != 0 {
		t.Fatalf("workspaces after a refusal: %v, %v", entries, err)
	}
	commitFixture(t, source)
	if _, err := rt.CreateWorkspace(t.Context(), "no-such-revision"); err == nil {
		t.Fatal("created a workspace at an unknown revision")
	}
	for name, opts := range map[string]runtime.Options{
		"no data directory":       {Workspace: source},
		"relative data directory": {DataDir: "data", Workspace: source},
		"relative workspace":      {DataDir: dataDir, Workspace: "checkout"},
	} {
		if _, err := runtime.New(opts).CreateWorkspace(t.Context(), ""); err == nil {
			t.Errorf("%s: created a workspace", name)
		}
	}
	if list := fixtureGit(t, source, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Fatalf("refusals registered worktrees:\n%s", list)
	}
}

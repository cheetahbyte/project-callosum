package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// fixtureRepo makes dir a synthetic Git repository with one commit and
// returns that commit.
func fixtureRepo(t *testing.T, dir string) string {
	t.Helper()
	git := func(args ...string) string {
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
	git("init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "README.md"), "source\n")
	git("add", "README.md")
	git("commit", "-q", "-m", "initial")
	return git("rev-parse", "HEAD")
}

// workspace create prints the created checkout as one JSON object, without
// Soma settings, and reports a failure on stderr with nothing on stdout.
func TestWorkspaceCreatePrintsJSON(t *testing.T) {
	dir, home := workspace(t)
	env := []string{"CALLOSUM_HOME=" + home, "PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	if out, diag, code := runChild(t, dir, env, "workspace", "create"); code != 1 || out != "" || !strings.Contains(diag, "not in a Git repository") {
		t.Fatalf("outside a repository: status %d stdout %q stderr %q", code, out, diag)
	}
	head := fixtureRepo(t, dir)
	source, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}

	out, diag, code := runChild(t, dir, env, "workspace", "create", "--revision", "HEAD")
	var view struct {
		Version            int
		Path, Base, Source string
	}
	if code != 0 || diag != "" || strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &view) != nil {
		t.Fatalf("create: status %d stdout %q stderr %q", code, out, diag)
	}
	root, err := filepath.EvalSymlinks(filepath.Join(home, "workspaces"))
	if err != nil || view.Version != 1 || view.Base != head || view.Source != source || filepath.Dir(view.Path) != root {
		t.Fatalf("view = %+v, want base %s from %s in %s (%v)", view, head, source, root, err)
	}
	if b, err := os.ReadFile(filepath.Join(view.Path, "README.md")); err != nil || string(b) != "source\n" {
		t.Fatalf("README in the created workspace = %q, %v", b, err)
	}

	if out, diag, code := runChild(t, dir, env, "workspace", "create", "--revision", "no-such-revision"); code != 1 || out != "" || !strings.Contains(diag, "unknown revision") {
		t.Errorf("unknown revision: status %d stdout %q stderr %q", code, out, diag)
	}
	for _, args := range [][]string{{"workspace"}, {"workspace", "remove", view.Path}, {"workspace", "create", "extra"}, {"workspace", "create", "--model", "m"}} {
		if out, _, code := runChild(t, dir, env, args...); code != 2 || out != "" {
			t.Errorf("%v: status %d stdout %q, want usage error", args, code, out)
		}
	}
}

func TestWorkspaceHelpAndPrivateParseErrors(t *testing.T) {
	var out, diag bytes.Buffer
	code := workspaceCommand([]string{"cleanup", "restore", "--help"}, &out, &diag)
	if code != 0 || diag.Len() != 0 || out.String() != "Usage: callosum workspace cleanup restore RETIREMENT_ID\n" {
		t.Fatalf("help: status %d, stdout %q, stderr %q", code, &out, &diag)
	}
	out.Reset()
	code = workspaceCommand([]string{"cleanup", "enable", "--grace", "private-value"}, &out, &diag)
	if code != 2 || out.Len() != 0 || !strings.HasPrefix(diag.String(), "Usage:") || strings.Contains(diag.String(), "private-value") {
		t.Fatalf("parse failure: status %d, stdout %q, stderr %q", code, &out, &diag)
	}
}

func TestWorkspaceCleanupPolicyIsExplicit(t *testing.T) {
	dir, home := workspace(t)
	fixtureRepo(t, dir)
	env := []string{"CALLOSUM_HOME=" + home, "PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	for _, args := range [][]string{{"enable"}, {"enable", "--target", "main", "--grace", "-1h"}, {"keep"}, {"release"}, {"disable", "other"}} {
		if out, _, code := runChild(t, dir, env, append([]string{"workspace", "cleanup"}, args...)...); code != 2 || out != "" {
			t.Fatalf("%v: status %d stdout %s", args, code, out)
		}
	}
	command := func(args ...string) string {
		t.Helper()
		out, diag, code := runChild(t, dir, env, args...)
		if code != 0 || !json.Valid([]byte(out)) || diag != "" {
			t.Fatalf("%v: status %d, %.300s %.200s", args, code, out, diag)
		}
		return out
	}
	var created runtime.CreatedWorkspaceView
	if err := json.Unmarshal([]byte(command("workspace", "create", "--branch", "topic")), &created); err != nil {
		t.Fatal(err)
	}
	read := func() runtime.WorkspaceCleanupView {
		t.Helper()
		var view runtime.WorkspaceCleanupView
		if err := json.Unmarshal([]byte(command("read", "workspace-cleanup")), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	if read().Policy.Enabled {
		t.Fatal("cleanup on by default")
	}
	command("workspace", "cleanup", "enable", "--target", "main")
	if p := read().Policy; !p.Enabled || p.Target != "main" || p.Grace != 24*time.Hour || p.DeleteBranch || p.GitHub {
		t.Fatalf("unexpected default policy: %+v", p)
	}
	for _, action := range []string{"keep", "release"} {
		command("workspace", "cleanup", action, created.Path)
		found := false
		for _, w := range read().Checkouts {
			if w.Path == created.Path && w.Branch == "topic" && w.Kept == (action == "keep") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s did not update %s", action, created.Path)
		}
	}
	command("workspace", "cleanup", "enable", "--target", "main", "--grace", "48h", "--delete-branch")
	if p := read().Policy; !p.DeleteBranch || p.Grace != 48*time.Hour {
		t.Fatalf("custom policy: %+v", p)
	}
	command("workspace", "cleanup", "disable")
	if read().Policy.Enabled {
		t.Fatal("cleanup still enabled")
	}
}
